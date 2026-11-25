#include <gtest/gtest.h>

#include "options.hpp"

using std::chrono::milliseconds;
using warden::parse_args;
using warden::parse_duration;

TEST(ParseDuration, AcceptsUnits) {
    EXPECT_EQ(parse_duration("250ms"), milliseconds(250));
    EXPECT_EQ(parse_duration("30s"), milliseconds(30000));
    EXPECT_EQ(parse_duration("2m"), milliseconds(120000));
    EXPECT_EQ(parse_duration("5"), milliseconds(5000));
}

TEST(ParseDuration, RejectsGarbage) {
    for (const char* bad : {"", "-1s", "s", "10h", "1.5s", "abc", "99999999999s", " 5s"}) {
        EXPECT_FALSE(parse_duration(bad).has_value()) << bad;
    }
}

TEST(ParseArgs, FullCommandLine) {
    const auto r = parse_args({"--timeout", "30s", "--grace", "500ms", "--out", "/tmp/u.json", "--", "app", "-x", "--y"});
    ASSERT_TRUE(r.options.has_value()) << r.error;
    EXPECT_EQ(r.options->timeout, milliseconds(30000));
    EXPECT_EQ(r.options->grace, milliseconds(500));
    EXPECT_EQ(r.options->out_path, "/tmp/u.json");
    const std::vector<std::string> cmd{"app", "-x", "--y"};
    EXPECT_EQ(r.options->command, cmd);
}

TEST(ParseArgs, DefaultsAndMinimal) {
    const auto r = parse_args({"--", "app"});
    ASSERT_TRUE(r.options.has_value());
    EXPECT_FALSE(r.options->timeout.has_value());
    EXPECT_EQ(r.options->grace, milliseconds(2000));
    EXPECT_FALSE(r.options->out_path.has_value());
}

TEST(ParseArgs, Errors) {
    EXPECT_FALSE(parse_args({}).options);
    EXPECT_FALSE(parse_args({"--"}).options);
    EXPECT_FALSE(parse_args({"--timeout"}).options);
    EXPECT_FALSE(parse_args({"--timeout", "0s", "--", "app"}).options);
    EXPECT_FALSE(parse_args({"--timeout", "soon", "--", "app"}).options);
    EXPECT_FALSE(parse_args({"--out", "", "--", "app"}).options);
    EXPECT_FALSE(parse_args({"app"}).options) << "command must come after --";
    EXPECT_FALSE(parse_args({"--memory", "1g", "--", "app"}).options) << "warden never enforces limits";
}
