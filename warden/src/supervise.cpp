#include "supervise.hpp"

#include <fcntl.h>
#include <signal.h>
#include <sys/prctl.h>
#include <sys/wait.h>
#include <unistd.h>

#include <cerrno>
#include <chrono>
#include <cstring>
#include <ctime>
#include <string>
#include <vector>

#include "meter.hpp"

namespace warden {

namespace {

using Clock = std::chrono::steady_clock;
using std::chrono::milliseconds;

constexpr int kForwarded[] = {SIGTERM, SIGINT, SIGHUP, SIGQUIT, SIGUSR1, SIGUSR2};

sigset_t supervised_set() {
    sigset_t set;
    sigemptyset(&set);
    sigaddset(&set, SIGCHLD);
    for (const int s : kForwarded) {
        sigaddset(&set, s);
    }
    return set;
}

timespec to_timespec(milliseconds d) {
    if (d.count() < 0) {
        d = milliseconds(0);
    }
    timespec ts{};
    ts.tv_sec = static_cast<time_t>(d.count() / 1000);
    ts.tv_nsec = static_cast<long>((d.count() % 1000) * 1000000L);
    return ts;
}

// Reaps every exited child without blocking. Returns true if the main child was reaped.
bool reap(pid_t main_child, int& main_status, Usage& u) {
    bool main_done = false;
    for (;;) {
        int status = 0;
        const pid_t p = ::waitpid(-1, &status, WNOHANG);
        if (p > 0) {
            if (p == main_child) {
                main_status = status;
                main_done = true;
            } else {
                ++u.reaped_orphans;  // orphan reparented to us (subreaper / PID 1)
            }
            continue;
        }
        if (p < 0 && errno == EINTR) {
            continue;
        }
        return main_done;  // 0: children still running; -1/ECHILD: none left
    }
}

}  // namespace

const char* signal_name(int sig) {
    switch (sig) {
        case SIGTERM: return "SIGTERM";
        case SIGINT: return "SIGINT";
        case SIGHUP: return "SIGHUP";
        case SIGQUIT: return "SIGQUIT";
        case SIGUSR1: return "SIGUSR1";
        case SIGUSR2: return "SIGUSR2";
        case SIGKILL: return "SIGKILL";
        case SIGCHLD: return "SIGCHLD";
        default: return "SIG?";
    }
}

int supervise(const Options& opt, Usage& u) {
    const auto start = Clock::now();
    u.timeout_ms = opt.timeout ? opt.timeout->count() : 0;

    // Become a subreaper so orphans are reaped here even when we are not PID 1 (chaos C5).
    (void)::prctl(PR_SET_CHILD_SUBREAPER, 1);

    const sigset_t set = supervised_set();
    sigset_t original;
    if (::sigprocmask(SIG_BLOCK, &set, &original) != 0) {
        u.exit_reason = "spawn_failed";
        u.spawn_error = std::string("sigprocmask: ") + std::strerror(errno);
        u.exit_code = kExitSpawnFailed;
        return u.exit_code;
    }

    // A close-on-exec pipe tells us whether exec succeeded: EOF means it did.
    int err_pipe[2];
    if (::pipe2(err_pipe, O_CLOEXEC) != 0) {
        u.exit_reason = "spawn_failed";
        u.spawn_error = std::string("pipe2: ") + std::strerror(errno);
        u.exit_code = kExitSpawnFailed;
        return u.exit_code;
    }

    std::vector<char*> argv;
    argv.reserve(opt.command.size() + 1);
    for (const auto& a : opt.command) {
        argv.push_back(const_cast<char*>(a.c_str()));
    }
    argv.push_back(nullptr);

    const pid_t child = ::fork();
    if (child < 0) {
        u.exit_reason = "spawn_failed";
        u.spawn_error = std::string("fork: ") + std::strerror(errno);
        u.exit_code = kExitSpawnFailed;
        ::close(err_pipe[0]);
        ::close(err_pipe[1]);
        return u.exit_code;
    }
    if (child == 0) {
        // Child: own process group so signals reach the whole tree; restore the signal mask.
        ::close(err_pipe[0]);
        (void)::setpgid(0, 0);
        (void)::sigprocmask(SIG_SETMASK, &original, nullptr);
        ::execvp(argv[0], argv.data());
        const int e = errno;
        (void)!::write(err_pipe[1], &e, sizeof e);
        ::_exit(kExitSpawnFailed);
    }
    (void)::setpgid(child, child);  // also set from the parent to avoid a race
    ::close(err_pipe[1]);
    int exec_errno = 0;
    ssize_t n;
    do {
        n = ::read(err_pipe[0], &exec_errno, sizeof exec_errno);
    } while (n < 0 && errno == EINTR);
    ::close(err_pipe[0]);
    const bool spawn_failed = (n == static_cast<ssize_t>(sizeof exec_errno));

    bool timed_out = false;
    bool killed = false;
    int main_status = 0;
    bool main_done = false;
    const auto deadline = opt.timeout ? start + *opt.timeout : Clock::time_point::max();
    auto kill_at = Clock::time_point::max();

    while (!main_done) {
        const auto now = Clock::now();
        if (!timed_out && now >= deadline) {
            timed_out = true;
            (void)::kill(-child, SIGTERM);
            kill_at = now + opt.grace;
        }
        if (timed_out && !killed && now >= kill_at) {
            killed = true;
            (void)::kill(-child, SIGKILL);
        }
        auto next = std::min(deadline, kill_at);
        if (timed_out && killed) {
            next = Clock::time_point::max();
        }
        milliseconds wait = milliseconds(1000);
        if (next != Clock::time_point::max()) {
            wait = std::min(wait, std::chrono::duration_cast<milliseconds>(next - now) + milliseconds(1));
        }
        const timespec ts = to_timespec(wait);
        siginfo_t info{};
        const int sig = ::sigtimedwait(&set, &info, &ts);
        if (sig < 0) {
            if (errno == EAGAIN || errno == EINTR) {
                main_done = reap(child, main_status, u);  // in case SIGCHLD coalesced
                continue;
            }
            break;  // unexpected; fall through to cleanup
        }
        if (sig == SIGCHLD) {
            main_done = reap(child, main_status, u);
        } else {
            u.forwarded_signals.emplace_back(signal_name(sig));
            (void)::kill(-child, sig);
        }
    }

    // The main child is gone: stop anything left in its process group, then reap it.
    (void)::kill(-child, SIGKILL);
    const auto settle_until = Clock::now() + milliseconds(200);
    while (Clock::now() < settle_until) {
        int ignored = 0;
        reap(child, ignored, u);  // the only place children are reaped and counted
        siginfo_t peek{};
        if (::waitid(P_ALL, 0, &peek, WEXITED | WNOHANG | WNOWAIT) != 0 && errno == ECHILD) {
            break;  // no children left
        }
        const timespec nap = to_timespec(milliseconds(10));
        ::nanosleep(&nap, nullptr);
    }

    (void)::sigprocmask(SIG_SETMASK, &original, nullptr);
    u.wall_ms = std::chrono::duration_cast<milliseconds>(Clock::now() - start).count();
    meter(u);

    if (spawn_failed) {
        u.exit_reason = "spawn_failed";
        u.spawn_error = std::strerror(exec_errno);
        u.exit_code = kExitSpawnFailed;
    } else if (timed_out) {
        u.exit_reason = "timeout";
        u.exit_code = kExitTimeout;
        if (WIFSIGNALED(main_status)) {
            u.signal = WTERMSIG(main_status);
        }
    } else if (WIFSIGNALED(main_status)) {
        u.exit_reason = "signaled";
        u.signal = WTERMSIG(main_status);
        u.exit_code = 128 + WTERMSIG(main_status);
    } else {
        u.exit_reason = "exited";
        u.exit_code = WEXITSTATUS(main_status);
    }
    return u.exit_code;
}

}  // namespace warden
