#include "meter.hpp"

#include <sys/resource.h>

#include <cctype>
#include <fstream>
#include <string>

namespace warden {

std::optional<std::uint64_t> read_cgroup_u64(const std::string& path) {
    std::ifstream in(path);
    if (!in) {
        return std::nullopt;
    }
    std::string text;
    in >> text;
    if (text.empty() || text.size() > 20) {
        return std::nullopt;
    }
    std::uint64_t v = 0;
    for (const char c : text) {
        if (std::isdigit(static_cast<unsigned char>(c)) == 0) {
            return std::nullopt;  // includes "max"
        }
        v = v * 10 + static_cast<std::uint64_t>(c - '0');
    }
    return v;
}

void meter(Usage& u, const std::string& cgroup_root) {
    struct rusage ru {};
    if (::getrusage(RUSAGE_CHILDREN, &ru) == 0) {
        u.cpu_user_ms = static_cast<std::int64_t>(ru.ru_utime.tv_sec) * 1000 + ru.ru_utime.tv_usec / 1000;
        u.cpu_sys_ms = static_cast<std::int64_t>(ru.ru_stime.tv_sec) * 1000 + ru.ru_stime.tv_usec / 1000;
        u.max_rss_kb = ru.ru_maxrss;  // kilobytes on Linux
    }
    u.cgroup_memory_peak_bytes = read_cgroup_u64(cgroup_root + "/memory.peak");
    u.cgroup_pids_peak = read_cgroup_u64(cgroup_root + "/pids.peak");
}

}  // namespace warden
