#include "usage.hpp"

#include <fcntl.h>
#include <unistd.h>

#include <cerrno>
#include <cstdio>
#include <cstring>
#include <sstream>

namespace warden {

std::string json_escape(const std::string& s) {
    std::string out;
    out.reserve(s.size() + 2);
    for (const char ch : s) {
        const auto c = static_cast<unsigned char>(ch);
        switch (c) {
            case '"': out += "\\\""; break;
            case '\\': out += "\\\\"; break;
            case '\n': out += "\\n"; break;
            case '\r': out += "\\r"; break;
            case '\t': out += "\\t"; break;
            default:
                if (c < 0x20) {
                    char buf[8];
                    std::snprintf(buf, sizeof buf, "\\u%04x", c);
                    out += buf;
                } else {
                    out += static_cast<char>(c);
                }
        }
    }
    return out;
}

namespace {

template <typename T>
std::string opt_number(const std::optional<T>& v) {
    return v ? std::to_string(*v) : "null";
}

}  // namespace

std::string to_json(const Usage& u) {
    std::ostringstream o;
    o << "{\n"
      << "  \"display_only\": true,\n"
      << "  \"exit_reason\": \"" << json_escape(u.exit_reason) << "\",\n"
      << "  \"exit_code\": " << u.exit_code << ",\n"
      << "  \"signal\": " << opt_number(u.signal) << ",\n"
      << "  \"spawn_error\": " << (u.spawn_error.empty() ? "null" : "\"" + json_escape(u.spawn_error) + "\"") << ",\n"
      << "  \"wall_ms\": " << u.wall_ms << ",\n"
      << "  \"timeout_ms\": " << u.timeout_ms << ",\n"
      << "  \"cpu_user_ms\": " << u.cpu_user_ms << ",\n"
      << "  \"cpu_sys_ms\": " << u.cpu_sys_ms << ",\n"
      << "  \"max_rss_kb\": " << u.max_rss_kb << ",\n"
      << "  \"cgroup_memory_peak_bytes\": " << opt_number(u.cgroup_memory_peak_bytes) << ",\n"
      << "  \"cgroup_pids_peak\": " << opt_number(u.cgroup_pids_peak) << ",\n"
      << "  \"reaped_orphans\": " << u.reaped_orphans << ",\n"
      << "  \"forwarded_signals\": [";
    for (std::size_t i = 0; i < u.forwarded_signals.size(); ++i) {
        o << (i ? ", " : "") << "\"" << json_escape(u.forwarded_signals[i]) << "\"";
    }
    o << "]\n}\n";
    return o.str();
}

bool write_atomic(const std::string& path, const std::string& content, std::string& error) {
    const std::string tmp = path + ".tmp";
    const int fd = ::open(tmp.c_str(), O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
    if (fd < 0) {
        error = "open " + tmp + ": " + std::strerror(errno);
        return false;
    }
    std::size_t written = 0;
    while (written < content.size()) {
        const ssize_t n = ::write(fd, content.data() + written, content.size() - written);
        if (n < 0) {
            if (errno == EINTR) {
                continue;
            }
            error = "write " + tmp + ": " + std::strerror(errno);
            ::close(fd);
            return false;
        }
        written += static_cast<std::size_t>(n);
    }
    if (::fsync(fd) != 0) {
        error = "fsync " + tmp + ": " + std::strerror(errno);
        ::close(fd);
        return false;
    }
    if (::close(fd) != 0) {
        error = "close " + tmp + ": " + std::strerror(errno);
        return false;
    }
    if (::rename(tmp.c_str(), path.c_str()) != 0) {
        error = "rename " + tmp + ": " + std::strerror(errno);
        return false;
    }
    return true;
}

}  // namespace warden
