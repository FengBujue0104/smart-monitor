package ui

// Version 由 build.bat 通过 -ldflags "-X smonitor/ui.Version=..." 注入；
// 直接 `go build`（如 CI 之外的本地调试）时为 "dev"。
var Version = "dev"
