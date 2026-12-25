#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

release_dir="${SCOMM_DIST_DIR:-$PWD/dist}"
mac_format="${SCOMM_MAC_FORMAT:-dmg}"
case "$mac_format" in
    dmg) mac_instructions='挂载 DMG 并将应用拖入 Applications。' ;;
    zip) mac_instructions='解压 ZIP 并将应用拖入 Applications。' ;;
    *) printf 'SCOMM_MAC_FORMAT 必须为 dmg 或 zip。\n' >&2; exit 2 ;;
esac
app_version="$(awk -F '"' '/^version = "/ {print $2; exit}' viva.toml)"
mac_archive="SCOMMViva-macos-arm64.$mac_format"
mkdir -p "$release_dir"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/scomm-release.XXXXXXXX")"
cleanup_release_work_dir() {
    rm -rf -- "$work_dir"
}
trap cleanup_release_work_dir EXIT

go tool viva package -target darwin -arch arm64 -format "$mac_format" \
    -sign-identity "${APPLE_SIGNING_IDENTITY:--}" -o "$work_dir/SCOMM Viva.app"
go tool viva package -target windows -arch amd64 -format zip -o "$work_dir" -no-sign
go tool viva package -target linux -arch amd64 -format tar.gz -o "$work_dir"

mac_images=("$work_dir"/*-darwin-arm64."$mac_format")
windows_archives=("$work_dir"/*-windows-amd64.zip)
linux_archives=("$work_dir"/*-linux-amd64.tar.gz)
staged="$work_dir/release"
mkdir -p "$staged/third-party"
mv "${mac_images[0]}" "$staged/$mac_archive"
mv "${windows_archives[0]}" "$staged/SCOMMViva-windows-amd64.zip"
mv "${linux_archives[0]}" "$staged/SCOMMViva-linux-amd64.tar.gz"

zip -q "$staged/SCOMMViva-docs.zip" README.md docs/quick.csv docs/batch.csv docs/reply.csv docs/screenshots/*.png
{
    printf '# SCOMM Viva %s 发布包\n\n' "$app_version"
    printf '| 平台 | 安装方式 |\n| --- | --- |\n'
    printf '| macOS 13+ · Apple Silicon | %s 该开发包使用本机临时签名。 |\n' "$mac_instructions"
    cat <<'RELEASE_README'
| Windows x64 | 解压 ZIP 后运行 SCOMMViva.exe。 |
| Linux x64 | 解压 tar.gz 后运行 SCOMMViva。需要 X11 或 XWayland、XCB、Pango、Cairo 和 CJK 字体。 |

[完整手册和 CSV 示例](SCOMMViva-docs.zip)收录串口、TCP/UDP、透传和文件收发的使用方法。
构建、签名和依赖信息见 [BUILD_INFO.md](BUILD_INFO.md)。

```sh
shasum -a 256 -c SHA256SUMS
```
RELEASE_README
} > "$staged/README.md"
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
    printf '# SCOMM Viva %s 构建信息\n\n' "$app_version"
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
    shasum -a 256 "$mac_archive" SCOMMViva-windows-amd64.zip \
        SCOMMViva-linux-amd64.tar.gz README.md BUILD_INFO.md SCOMMViva-docs.zip \
        third-party/*.txt > SHA256SUMS
    shasum -a 256 -c SHA256SUMS
)


mkdir -p "$release_dir/third-party"
mv -f "$staged/third-party/"*.txt "$release_dir/third-party/"
rmdir "$staged/third-party"
mv -f "$staged/"* "$release_dir/"
