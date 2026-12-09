module github.com/Happier-X/MoonTVPlus/apps/android-mygo

// go 行必须 >= 依赖要求的版本：mygo v1.0.0-beta.8 自己的 go.mod 声明 go 1.27.3，
// 低于它时 `go mod tidy` 会自动抬高这一行，产生意料之外的 go.mod 改动。
// 具体补丁版见 DEPENDENCIES.md（建议用 go1.27.5 构建，并把 `go version` 记进验收记录）。
go 1.27.3

require github.com/egoist/mygo v1.0.0-beta.8

tool github.com/egoist/mygo/cmd/mygo
