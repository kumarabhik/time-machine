// Resource metering from the OS (getrusage) and cgroup v2 files. Display only (§33.7).
#pragma once

#include <cstdint>
#include <optional>
#include <string>

#include "usage.hpp"

namespace warden {

// Reads a single unsigned integer from a cgroup file such as memory.peak. Missing file,
// "max" or garbage yields nullopt.
std::optional<std::uint64_t> read_cgroup_u64(const std::string& path);

// Fills cpu, max RSS and cgroup peaks into u. cgroup_root defaults to /sys/fs/cgroup.
void meter(Usage& u, const std::string& cgroup_root = "/sys/fs/cgroup");

}  // namespace warden
