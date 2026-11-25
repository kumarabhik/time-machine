// warden: sandbox PID 1 supervisor for Time Machine (design doc §30, roadmap S05).
#include <cstdio>
#include <string>
#include <vector>

#include "options.hpp"
#include "supervise.hpp"
#include "usage.hpp"

int main(int argc, char** argv) {
    std::vector<std::string> args(argv + 1, argv + argc);
    const warden::ParseResult parsed = warden::parse_args(args);
    if (!parsed.options) {
        std::fprintf(stderr, "warden: %s\n%s", parsed.error.c_str(), warden::usage_text());
        return warden::kExitUsage;
    }
    const warden::Options& opt = *parsed.options;

    warden::Usage usage;
    const int code = warden::supervise(opt, usage);

    if (opt.out_path) {
        std::string error;
        if (!warden::write_atomic(*opt.out_path, warden::to_json(usage), error)) {
            // Usage is display-only, so failing to write it never changes the exit code.
            std::fprintf(stderr, "warden: could not write usage: %s\n", error.c_str());
        }
    }
    return code;
}
