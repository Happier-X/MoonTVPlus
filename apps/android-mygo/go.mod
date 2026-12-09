module github.com/Happier-X/MoonTVPlus/apps/android-mygo

// go 行必须 >= 依赖要求的版本：mygo v1.0.0-beta.8 自己的 go.mod 声明 go 1.27.3，
// 低于它时 `go mod tidy` 会自动抬高这一行，产生意料之外的 go.mod 改动。
// 具体补丁版见 DEPENDENCIES.md（建议用 go1.27.5 构建，并把 `go version` 记进验收记录）。
go 1.27.3

require github.com/egoist/mygo v1.0.0-beta.8

require (
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/klauspost/compress v1.18.6 // indirect
	github.com/ulikunitz/xz v0.5.15 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.59.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

tool github.com/egoist/mygo/cmd/mygo
