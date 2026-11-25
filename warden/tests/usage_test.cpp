#include <gtest/gtest.h>
#include <unistd.h>

#include <cstdio>
#include <fstream>
#include <sstream>

#include "meter.hpp"
#include "usage.hpp"

TEST(JsonEscape, EscapesControlAndQuotes) {
    EXPECT_EQ(warden::json_escape("a\"b\\c\nd\te"), "a\\\"b\\\\c\\nd\\te");
    EXPECT_EQ(warden::json_escape(std::string("\x01", 1)), "\\u0001");
}

TEST(ToJson, MarksDisplayOnlyAndNulls) {
    warden::Usage u;
    u.exit_reason = "exited";
    u.exit_code = 0;
    u.forwarded_signals = {"SIGTERM", "SIGINT"};
    const std::string j = warden::to_json(u);
    EXPECT_NE(j.find("\"display_only\": true"), std::string::npos);
    EXPECT_NE(j.find("\"signal\": null"), std::string::npos);
    EXPECT_NE(j.find("\"cgroup_memory_peak_bytes\": null"), std::string::npos);
    EXPECT_NE(j.find("\"forwarded_signals\": [\"SIGTERM\", \"SIGINT\"]"), std::string::npos);
}

TEST(WriteAtomic, WritesAndLeavesNoTmp) {
    char dir[] = "/tmp/wardenXXXXXX";
    ASSERT_NE(::mkdtemp(dir), nullptr);
    const std::string path = std::string(dir) + "/usage.json";
    std::string err;
    ASSERT_TRUE(warden::write_atomic(path, "{}\n", err)) << err;
    std::ifstream in(path);
    std::stringstream ss;
    ss << in.rdbuf();
    EXPECT_EQ(ss.str(), "{}\n");
    EXPECT_NE(::access((path + ".tmp").c_str(), F_OK), 0);
    std::remove(path.c_str());
    ::rmdir(dir);
}

TEST(WriteAtomic, ReportsErrors) {
    std::string err;
    EXPECT_FALSE(warden::write_atomic("/nonexistent-dir/usage.json", "{}", err));
    EXPECT_FALSE(err.empty());
}

TEST(ReadCgroup, ParsesNumbersOnly) {
    char path[] = "/tmp/cgXXXXXX";
    const int fd = ::mkstemp(path);
    ASSERT_GE(fd, 0);
    ::close(fd);
    auto write = [&](const char* s) {
        std::ofstream o(path, std::ios::trunc);
        o << s;
    };
    write("12345\n");
    EXPECT_EQ(warden::read_cgroup_u64(path), 12345u);
    write("max\n");
    EXPECT_FALSE(warden::read_cgroup_u64(path).has_value());
    write("");
    EXPECT_FALSE(warden::read_cgroup_u64(path).has_value());
    std::remove(path);
    EXPECT_FALSE(warden::read_cgroup_u64("/nonexistent/memory.peak").has_value());
}
