#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

release_dir="$PWD/dist"
mkdir -p "$release_dir"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/scomm-release.XXXXXXXX")"
cleanup_release_work_dir() {
    rm -rf -- "$work_dir"
}
trap cleanup_release_work_dir EXIT

go tool viva package -target darwin -arch arm64 -format dmg \
    -sign-identity "${APPLE_SIGNING_IDENTITY:--}" -o "$work_dir/SCOMM Viva.app"
go tool viva package -target windows -arch amd64 -format zip -o "$work_dir" -no-sign
go tool viva package -target linux -arch amd64 -format tar.gz -o "$work_dir"

mac_images=("$work_dir"/*-darwin-arm64.dmg)
windows_archives=("$work_dir"/*-windows-amd64.zip)
linux_archives=("$work_dir"/*-linux-amd64.tar.gz)
staged="$work_dir/release"
mkdir -p "$staged/third-party"
mv "${mac_images[0]}" "$staged/SCOMMViva-macos-arm64.dmg"
mv "${windows_archives[0]}" "$staged/SCOMMViva-windows-amd64.zip"
mv "${linux_archives[0]}" "$staged/SCOMMViva-linux-amd64.tar.gz"

zip -q "$staged/SCOMMViva-docs.zip" README.md docs/quick.csv docs/batch.csv docs/reply.csv
cat > "$staged/README.md" <<'RELEASE_README'
# SCOMM Viva 1.0.2 发布包

| 平台 | 安装方式 |
| --- | --- |
| macOS 13+ · Apple Silicon | 挂载 DMG 并拖入 Applications。该开发包使用本机临时签名。 |
| Windows x64 | 解压 ZIP 后运行 SCOMMViva.exe。 |
| Linux x64 | 解压 tar.gz 后运行 SCOMMViva。需要 X11 或 XWayland、XCB、Pango、Cairo 和 CJK 字体。 |

[完整手册和 CSV 示例](SCOMMViva-docs.zip)收录串口、TCP/UDP、透传和文件收发的使用方法。
构建、签名和依赖信息见 [BUILD_INFO.md](BUILD_INFO.md)。

```sh
shasum -a 256 -c SHA256SUMS
```
RELEASE_README
for module in github.com/vivaui/viva samuelks.com/serial samuelks.com/iokit \
    github.com/ebitengine/purego golang.org/x/net golang.org/x/sys golang.org/x/text; do
    module_dir="$(go list -m -f '{{.Dir}}' "$module")"
    license_name="${module//\//-}"
    install -m 0644 "$module_dir/LICENSE" "$staged/third-party/$license_name.txt"
    if [[ -f "$module_dir/PATENTS" ]]; then
        install -m 0644 "$module_dir/PATENTS" "$staged/third-party/$license_name-PATENTS.txt"
    fi
done

{
    printf '# SCOMM Viva 构建信息\n\n'
    printf -- '- UTC 构建日期 `%s`\n' "$(date -u +%FT%TZ)"
    printf -- '- 工具链 `%s`\n' "$(go version)"
    printf -- '- 目标 `darwin/arm64`、`windows/amd64`、`linux/amd64`\n'
    if [[ "${APPLE_SIGNING_IDENTITY:--}" == "-" ]]; then
        printf -- '- macOS 包使用临时签名，供本机测试。\n'
    else
        printf -- '- macOS 包使用设置的签名标识。\n'
    fi
    printf -- '- Windows 和 Linux 包未签名。\n\n'
    printf '## Go 模块\n\n```text\n'
    go list -m all
    printf '```\n'
} > "$staged/BUILD_INFO.md"

(
    cd "$staged"
    shasum -a 256 SCOMMViva-macos-arm64.dmg SCOMMViva-windows-amd64.zip \
        SCOMMViva-linux-amd64.tar.gz README.md BUILD_INFO.md SCOMMViva-docs.zip \
        third-party/*.txt > SHA256SUMS
    shasum -a 256 -c SHA256SUMS
)


mkdir -p "$release_dir/third-party"
mv -f "$staged/third-party/"*.txt "$release_dir/third-party/"
rmdir "$staged/third-party"
mv -f "$staged/"* "$release_dir/"
