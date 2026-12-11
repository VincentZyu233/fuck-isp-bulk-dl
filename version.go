package main

// version 会在构建时由 scripts/build.py / Dockerfile 通过
// -ldflags "-X main.version=..." 覆盖。
var version = "0.1.0"
