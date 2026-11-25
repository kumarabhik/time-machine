// Integration tests: run the real warden binary as a subprocess (signals are process-wide, so
// in-process supervise() calls would be unreliable under a multithreaded test runner).
// Chaos cases from design doc §32.10: C1 (infinite loop), C5 (zombie/orphan), C6 (SIGTERM).
// C2 (memory bomb), C3 (fork bomb) and C4 (internet) need Docker flags: tests/chaos (Day 3).
#include <gtest/gtest.h>
#include <signal.h>
#include <sys/wait.h>
#include <unistd.h>

#include <chrono>
#include <cstdio>
#include <fstream>
#include <sstream>
#include <string>
#include <thread>
#include <vector>

#ifndef WARDEN_BIN
#error "WARDEN_BIN must be defined by CMake"
#endif

namespace {

struct WardenRun {
    int exit_code = -1;
    std::string usage;
    long elapsed_ms = 0;
};

std::string temp_path() {
    char path[] = "/tmp/usageXXXXXX";
    const int fd = ::mkstemp(path);
    ::close(fd);
    std::remove(path);
    return path;
}

// Runs warden with flags + "--" + cmd. If signal_after_ms >= 0, sends sig to warden then.
WardenRun run_warden(std::vector<std::string> flags, const std::vector<std::string>& cmd,
               long signal_after_ms = -1, int sig = SIGTERM) {
    const std::string out = temp_path();
    std::vector<std::string> args{WARDEN_BIN, "--out", out};
    args.insert(args.end(), flags.begin(), flags.end());
    args.push_back("--");
    args.insert(args.end(), cmd.begin(), cmd.end());

    const auto start = std::chrono::steady_clock::now();
    const pid_t pid = ::fork();
    if (pid == 0) {
        std::vector<char*> argv;
        for (auto& a : args) argv.push_back(a.data());
        argv.push_back(nullptr);
        ::execv(argv[0], argv.data());
        ::_exit(99);
    }
    if (signal_after_ms >= 0) {
        std::this_thread::sleep_for(std::chrono::milliseconds(signal_after_ms));
        ::kill(pid, sig);
    }
    int status = 0;
    ::waitpid(pid, &status, 0);
    WardenRun r;
    r.elapsed_ms = std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now() - start).count();
    r.exit_code = WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status);
    std::ifstream in(out);
    std::stringstream ss;
    ss << in.rdbuf();
    r.usage = ss.str();
    std::remove(out.c_str());
    return r;
}

bool has(const std::string& hay, const std::string& needle) { return hay.find(needle) != std::string::npos; }

}  // namespace

TEST(Supervise, PropagatesExitCodeAndWritesUsage) {
    const WardenRun r = run_warden({}, {"/bin/sh", "-c", "exit 7"});
    EXPECT_EQ(r.exit_code, 7);
    EXPECT_TRUE(has(r.usage, "\"exit_reason\": \"exited\"")) << r.usage;
    EXPECT_TRUE(has(r.usage, "\"exit_code\": 7")) << r.usage;
    EXPECT_TRUE(has(r.usage, "\"display_only\": true")) << r.usage;
}

TEST(Supervise, ChildKilledBySignalIsReported) {
    const WardenRun r = run_warden({}, {"/bin/sh", "-c", "kill -KILL $$"});
    EXPECT_EQ(r.exit_code, 128 + SIGKILL);
    EXPECT_TRUE(has(r.usage, "\"exit_reason\": \"signaled\"")) << r.usage;
    EXPECT_TRUE(has(r.usage, "\"signal\": 9")) << r.usage;
}

TEST(Supervise, SpawnFailureIsDistinctFromExit127) {
    const WardenRun r = run_warden({}, {"/definitely/not/a/program"});
    EXPECT_EQ(r.exit_code, 127);
    EXPECT_TRUE(has(r.usage, "\"exit_reason\": \"spawn_failed\"")) << r.usage;
    EXPECT_TRUE(has(r.usage, "No such file")) << r.usage;
}

// C1: infinite loop is stopped at the timeout.
TEST(Chaos, C1_InfiniteLoopKilledAtTimeout) {
    const WardenRun r = run_warden({"--timeout", "300ms", "--grace", "200ms"}, {"/bin/sh", "-c", "while :; do :; done"});
    EXPECT_EQ(r.exit_code, 124);
    EXPECT_TRUE(has(r.usage, "\"exit_reason\": \"timeout\"")) << r.usage;
    EXPECT_LT(r.elapsed_ms, 3000);
    EXPECT_TRUE(has(r.usage, "\"timeout_ms\": 300")) << r.usage;
}

// A child that ignores SIGTERM still dies: SIGKILL after the grace period.
TEST(Chaos, C1_TermIgnoringChildGetsKilledAfterGrace) {
    const WardenRun r = run_warden({"--timeout", "200ms", "--grace", "300ms"},
                             {"/bin/sh", "-c", "trap '' TERM; while :; do sleep 0.05; done"});
    EXPECT_EQ(r.exit_code, 124);
    EXPECT_GE(r.elapsed_ms, 450);
    EXPECT_LT(r.elapsed_ms, 3000);
}

// C5: an orphaned grandchild is reaped by warden (subreaper), not left as a zombie.
TEST(Chaos, C5_OrphanIsReaped) {
    const WardenRun r = run_warden({"--timeout", "5s"}, {"/bin/sh", "-c", "(sleep 0.1 &); sleep 0.5; exit 0"});
    EXPECT_EQ(r.exit_code, 0);
    EXPECT_TRUE(has(r.usage, "\"reaped_orphans\": 1")) << r.usage;
}

// C6: SIGTERM sent to warden is forwarded and the app exits cleanly.
TEST(Chaos, C6_SigtermIsForwarded) {
    const WardenRun r = run_warden({"--timeout", "10s"},
                             {"/bin/sh", "-c", "trap 'exit 0' TERM; while :; do sleep 0.05; done"},
                             /*signal_after_ms=*/400, SIGTERM);
    EXPECT_EQ(r.exit_code, 0) << r.usage;
    EXPECT_TRUE(has(r.usage, "\"forwarded_signals\": [\"SIGTERM\"]")) << r.usage;
    EXPECT_TRUE(has(r.usage, "\"exit_reason\": \"exited\"")) << r.usage;
    EXPECT_LT(r.elapsed_ms, 3000);
}

TEST(Meter, ReportsMaxRssOfChild) {
    // dd allocates one 40 MB block buffer, so the child RSS reaches about 40 MB.
    const WardenRun r = run_warden({"--timeout", "20s"}, {"/bin/sh", "-c", "dd if=/dev/zero of=/dev/null bs=40M count=1 2>/dev/null"});
    EXPECT_EQ(r.exit_code, 0) << r.usage;
    const auto pos = r.usage.find("\"max_rss_kb\": ");
    ASSERT_NE(pos, std::string::npos);
    const long rss = std::stol(r.usage.substr(pos + 14));
    EXPECT_GT(rss, 30000) << r.usage;
}
