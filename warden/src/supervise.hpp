// Process supervision: spawn, forward signals, reap, enforce the wall-clock timeout.
#pragma once

#include "options.hpp"
#include "usage.hpp"

namespace warden {

// Exit codes besides the child's own.
constexpr int kExitTimeout = 124;
constexpr int kExitSpawnFailed = 127;
constexpr int kExitUsage = 2;

// Runs opt.command and blocks until it finishes. Must be called from a single-threaded process:
// it blocks signals with sigprocmask and consumes them with sigtimedwait. Fills u and returns
// the exit code warden should exit with.
int supervise(const Options& opt, Usage& u);

const char* signal_name(int sig);

}  // namespace warden
