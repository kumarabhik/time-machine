cmake_minimum_required(VERSION 3.20)
project(warden LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

option(WARDEN_STATIC "Link the warden binary statically (for copying into any sandbox image)" ON)
option(WARDEN_SANITIZE "Build with AddressSanitizer and UndefinedBehaviorSanitizer" OFF)

add_compile_options(-Wall -Wextra -Wpedantic -Werror -Wshadow -Wconversion -Wno-sign-conversion)
if(WARDEN_SANITIZE)
  add_compile_options(-fsanitize=address,undefined -fno-omit-frame-pointer)
  add_link_options(-fsanitize=address,undefined)
endif()

add_library(warden_core STATIC
  src/options.cpp
  src/usage.cpp
  src/meter.cpp
  src/supervise.cpp)
target_include_directories(warden_core PUBLIC src)

add_executable(warden src/main.cpp)
target_link_libraries(warden PRIVATE warden_core)
if(WARDEN_STATIC AND NOT WARDEN_SANITIZE)
  target_link_options(warden PRIVATE -static)
endif()

include(CTest)
if(BUILD_TESTING)
  find_package(GTest REQUIRED)
  add_executable(warden_tests
    tests/options_test.cpp
    tests/usage_test.cpp
    tests/supervise_test.cpp)
  target_link_libraries(warden_tests PRIVATE warden_core GTest::gtest_main)
  # Integration tests run the real binary as a subprocess (signals are process-wide).
  target_compile_definitions(warden_tests PRIVATE WARDEN_BIN="$<TARGET_FILE:warden>")
  add_dependencies(warden_tests warden)
  include(GoogleTest)
  gtest_discover_tests(warden_tests)
endif()
