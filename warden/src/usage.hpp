// usage.json: resource usage reported by warden. DISPLAY ONLY: the guest is untrusted, so the
// Judge uses host-side Docker/cgroup stats instead (design doc §30, §33.7).
#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <vector>

namespace warden {

struct Usage {
    std::string exit_reason = "unknown";  // exited | signaled | timeout | spawn_failed
    int exit_code = -1;
    std::optional<int> signal;            // terminating signal of the child, if any
    std::string spawn_error;              // strerror text when exit_reason == spawn_failed
    std::int64_t wall_ms = 0;
    std::int64_t timeout_ms = 0;          // 0 = no timeout
    std::int64_t cpu_user_ms = 0;
    std::int64_t cpu_sys_ms = 0;
    std::int64_t max_rss_kb = 0;          // ru_maxrss of the largest child
    std::optional<std::uint64_t> cgroup_memory_peak_bytes;
    std::optional<std::uint64_t> cgroup_pids_peak;
    int reaped_orphans = 0;
    std::vector<std::string> forwarded_signals;
};

std::string json_escape(const std::string& s);

std::string to_json(const Usage& u);

// Writes to "<path>.tmp" then renames, so readers never see a half-written file.
bool write_atomic(const std::string& path, const std::string& content, std::string& error);

}  // namespace warden
