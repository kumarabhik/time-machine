// Command-line options for warden (design doc §30):
//   warden [--timeout 30s] [--grace 2s] [--out usage.json] -- <cmd> [args...]
#pragma once

#include <chrono>
#include <optional>
#include <string>
#include <vector>

namespace warden {

struct Options {
    std::optional<std::chrono::milliseconds> timeout;  // wall-clock limit; none = unlimited
    std::chrono::milliseconds grace{2000};             // SIGTERM -> SIGKILL delay on timeout
    std::optional<std::string> out_path;               // where usage.json is written
    std::vector<std::string> command;                  // program and its arguments
};

struct ParseResult {
    std::optional<Options> options;
    std::string error;  // set when options is empty
};

// Parses "250ms", "30s", "2m" or a bare number of seconds. Rejects negatives and garbage.
std::optional<std::chrono::milliseconds> parse_duration(const std::string& text);

ParseResult parse_args(const std::vector<std::string>& args);

const char* usage_text();

}  // namespace warden
