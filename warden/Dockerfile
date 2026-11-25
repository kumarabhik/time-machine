# Builds and tests warden in Linux (it is Linux-only: prctl, sigtimedwait, cgroup v2).
#   docker build -t tm-warden warden/                      # build + run tests (release + ASan/UBSan)
#   docker build --target artifact -o out warden/          # export the static binary to ./out
# trixie (GCC 14): GCC 12 libasan crashes on kernels with vm.mmap_rnd_bits=32 (ERR-007).
FROM debian:trixie-slim AS build
RUN apt-get update \
 && apt-get install -y --no-install-recommends cmake g++ make libgtest-dev \
 && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY CMakeLists.txt ./
COPY src ./src
COPY tests ./tests

# Sanitizer build first: tests must be clean under ASan + UBSan.
RUN cmake -S . -B build-asan -DCMAKE_BUILD_TYPE=Debug -DWARDEN_SANITIZE=ON \
 && cmake --build build-asan -j \
 && ctest --test-dir build-asan --output-on-failure

# Release build: static binary, tests run against it too.
RUN cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DWARDEN_STATIC=ON \
 && cmake --build build -j \
 && ctest --test-dir build --output-on-failure \
 && strip build/warden

FROM scratch AS artifact
COPY --from=build /src/build/warden /warden

FROM build AS default
