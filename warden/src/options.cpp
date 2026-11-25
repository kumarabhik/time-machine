#include "options.hpp"

#include <cctype>
#include <cstdint>
#include <limits>

namespace warden {

std::optional<std::chrono::milliseconds> parse_duration(const std::string& text) {
    if (text.empty()) {
        return std::nullopt;
    }
    std::size_t i = 0;
    std::uint64_t value = 0;
    constexpr std::uint64_t kMax = std::numeric_limits<std::uint32_t>::max();
    while (i < text.size() && std::isdigit(static_cast<unsigned char>(text[i])) != 0) {
        value = value * 10 + static_cast<std::uint64_t>(text[i] - '0');
        if (value > kMax) {
            return std::nullopt;
        }
        ++i;
    }
    if (i == 0) {
        return std::nullopt;  // no digits (also rejects a leading '-')
    }
    const std::string unit = text.substr(i);
    std::uint64_t ms = 0;
    if (unit == "ms") {
        ms = value;
    } else if (unit.empty() || unit == "s") {
        ms = value * 1000;
    } else if (unit == "m") {
        ms = value * 60 * 1000;
    } else {
        return std::nullopt;
    }
    return std::chrono::milliseconds(static_cast<std::chrono::milliseconds::rep>(ms));
}

ParseResult parse_args(const std::vector<std::string>& args) {
    Options opt;
    std::size_t i = 0;
    auto value_of = [&](const std::string& flag) -> std::optional<std::string> {
        if (i + 1 >= args.size()) {
            return std::nullopt;
        }
        (void)flag;
        ++i;
        return args[i];
    };

    for (; i < args.size(); ++i) {
        const std::string& a = args[i];
        if (a == "--") {
            ++i;
            break;
        }
        if (a == "--timeout" || a == "--grace") {
            auto v = value_of(a);
            if (!v) {
                return {std::nullopt, a + " needs a value"};
            }
            auto d = parse_duration(*v);
            if (!d || d->count() == 0) {
                return {std::nullopt, "invalid duration for " + a + ": " + *v};
            }
            if (a == "--timeout") {
                opt.timeout = d;
            } else {
                opt.grace = *d;
            }
        } else if (a == "--out") {
            auto v = value_of(a);
            if (!v || v->empty()) {
                return {std::nullopt, "--out needs a path"};
            }
            opt.out_path = *v;
        } else {
            return {std::nullopt, "unknown option: " + a + " (put the command after --)"};
        }
    }
    for (; i < args.size(); ++i) {
        opt.command.push_back(args[i]);
    }
    if (opt.command.empty()) {
        return {std::nullopt, "missing command after --"};
    }
    return {opt, ""};
}

const char* usage_text() {
    return "usage: warden [--timeout 30s] [--grace 2s] [--out usage.json] -- <cmd> [args...]\n"
           "  Runs <cmd> as a supervised child: forwards SIGTERM/SIGINT/SIGHUP/SIGQUIT/SIGUSR1/SIGUSR2,\n"
           "  reaps orphans, enforces the wall-clock timeout (SIGTERM, then SIGKILL after --grace)\n"
           "  and writes display-only resource usage to --out. Exit code: the child's, 128+signal,\n"
           "  124 on timeout, 127 if the command cannot be started, 2 on usage errors.\n";
}

}  // namespace warden
