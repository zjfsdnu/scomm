# SCOMM Viva

基于 Go 和 Viva 的串口网络二合一调试助手。一个窗口可以同时打开一路串口和一路网络连接。TCP 服务端可管理多个客户端。当前版本 **v1.0.6**，可在「帮助」中查看。

## 界面截图

![默认界面](docs/screenshots/scomm-viva-1.0.5.png)

![波特率下拉列表](docs/screenshots/scomm-viva-1.0.5-baud.png)

![展开工具面板](docs/screenshots/scomm-viva-1.0.5-tools.png)

原版 SCOMM 5.15 参考：

![SCOMM 5.15](docs/screenshots/scomm-5.15-windows.png)

| 系统 | 打开方式 |
| --- | --- |
| macOS Apple Silicon | 挂载 DMG 或解压 ZIP，将 SCOMM Viva.app 拖入 Applications。开发包使用临时签名，跨机器分发请用 Developer ID 签名并公证。如需调试局域网设备，请允许本地网络访问。 |
| Windows x64 | 解压 ZIP 并双击 SCOMMViva.exe。USB 转串口适配器使用自身驱动，端口号可在设备管理器中查看。 |
| Linux x64 | 解压 tar.gz 并运行其中的 SCOMMViva。桌面需要 X11 或 XWayland，以及 XCB、Pango、Cairo 和 CJK 字体。文件选择框需要 XDG Desktop Portal、Zenity 或 KDialog。 |

Debian 和 Ubuntu 可以用以下命令准备 Linux 的桌面依赖。

```sh
sudo apt install libxcb1 libpango-1.0-0 libpangocairo-1.0-0 libcairo2 fonts-noto-cjk
```

串口权限不足时确认设备所属组。在 Debian 和 Ubuntu，串口通常由 `dialout` 组管理，加入该组后重新登录。其他发行版可能使用不同的组。

## 快速开始

1. 在左侧选择「串口」或「网络」。串口号和波特率可从列表选择，也可直接输入。串口默认使用 115200、8N1 和无流控。网络地址使用 `主机:端口` 格式，IPv6 如 `[::1]:8080`。TCP Client 可清空本地地址，由系统选择。
2. 打开连接，在发送区选择「串口发送」或「网络发送」。TCP Server 的客户端选择和 UDP 目的地址位于网络面板。初始本地地址绑定回环。接收局域网连接时填入指定网卡 IP 或通配地址。
3. 文本支持 UTF-8 和 GBK，HEX 支持空格或逗号分隔。默认用 Enter 发送，Shift+Enter 换行。也可用 Ctrl+Enter 或 macOS 上的 ⌘+Enter 发送。在设置中关闭 Enter 发送后，Enter 用于换行。ASCII 模式下，发送框内多行内容的换行符可在左侧「发送设置 → 内容换行」选择 LF、CR 或 CRLF，默认 LF；「附加位… → 发送换行」用于在整条消息末尾追加行结束符。开启「解析转义」时，`\r\n` 等转义写法仍按原样解析。
4. 左侧「接收设置」和「发送设置」各自显示格式及选项。切换发送格式时，发送区内容会在 ASCII 与 HEX 之间同步转换；切换串口/网络设置标签时，发送区及发送设置同步切换。点顶部「工具」，或用左侧快捷指令、历史记录入口打开右侧面板。窄窗口会以弹窗显示同一工具面板。拖动左侧设置区或右侧工具面板与日志区之间的分隔线可改宽度。正常退出后，应用会保存调整过的宽度。批量延迟从上一条写入完成后开始计算。
5. 顶部「文件」可发送二进制文件、保存接收原始字节或写入 JSON Lines 日志。接收文件时，先选通道并开始保存，再让设备发送数据，结束后点击停止保存。使用 TCP 服务端时，原始接收文件会按到达顺序写入该网络通道上所有客户端的数据。

## 通信选项

- 串口支持 NONE、RTS/CTS、XON/XOFF。DTR/DSR 流控仅在 Windows 提供。驱动和适配器决定可用的波特率、校验位及状态信号。虚拟串口无物理信号。手动读取 CTS、DSR、DCD、RI 时会显示当前值。
- TCP 支持 IPv4 和 IPv6。TCP Server 可以按 IP/CIDR 启用黑名单或白名单。白名单为空时禁止接入。
- UDP 保留数据报边界。IPv4 广播需勾选「允许广播」。使用组播时选择对应地址族、本地绑定通配 IP 和目标端口，填写组播地址及系统网卡名。需要向组播地址发送时，再将该地址填入 UDP 发送目标。IPv6 链路本地组播目标需附上接口区域，例如 `[ff02::123%en0]:8080`。
- 串口和 TCP 按每条连接独立分包，达到结束符、最大包长或空闲间隔时产生一条记录。自动应答每帧执行首条匹配规则，只回复原始发送方。文本和 HEX 按包含关系匹配，正则使用 Go 的 RE2 语法。自动应答总开关在启动时关闭。
- 透传以原始字节工作，使用固定的网络对端。TCP Server 须明确选择一个客户端。UDP 反向透传仅接收与指定 IP 和端口相符的数据报。任一连接断开后，需要手动重新启动透传。
- 文件发送按块写入，可设置块尺寸和间隔。TCP 和串口的写入边界由对端协议决定。UDP 文件发送每块对应一个数据报。普通文件传输需要对端负责数据完整性和结束判定。发送文件前需停止自动应答、透传及同通道的循环发送，避免其他数据混入文件。
- SUM8、SUM16 采用低位截断。SUM16、CRC16/CCITT-FALSE 和 CRC32/IEEE 以高字节在前追加，CRC16/MODBUS 以低字节在前追加。CRC16/CCITT-FALSE 初值为 FFFF。
- 「时间戳日志」每行保存时间、通道、对端、方向和完整 HEX。「按日滚动」按本地日期创建文件。预览只显示每条记录的前 4096 字节。暂停显示或选中「接收数据不显示」时，接收、计数和文件保存继续工作。内存保留最近 5 万条、原始负载最多 32 MiB。
- 接收日志在文本模式下按数据中的 CRLF、LF 或 CR 分行，并保留内容中的空行。「按宽度换行」控制长行随窗口宽度折行。
- 通过 [快捷指令](docs/quick.csv)、[批量发送](docs/batch.csv) 和 [自动应答](docs/reply.csv) 示例了解新版 UTF-8 CSV。导入会追加记录。支持 Ctrl、Alt、Shift、Cmd、Primary 修饰键及 F1～F12，快捷键在应用聚焦时使用。快捷指令、批量发送和自动应答的文本内容也可在编辑窗口中选择内容换行符 LF、CR 或 CRLF；CSV 末尾的 `newline` 列用于保存该设置，旧版不含该列的 CSV 仍可导入（默认 LF）。

配置在关闭程序时保存到系统用户配置目录下的 `SCOMMViva/config.json`，也可以用 `SCOMM_CONFIG` 指定独立路径。默认启动时恢复参数，连接和自动发送由用户开启。

## 开发和打包

使用 Go 1.27.5 和 Viva v0.7.1。macOS 打包需要 Xcode Command Line Tools。三个发布目标可以在 Apple Silicon Mac 上打包。

```sh
go run .
bash scripts/check.sh
bash scripts/package.sh
cd dist
shasum -a 256 -c SHA256SUMS
```

发布目录包含三端安装包、构建信息、使用说明、CSV 示例和依赖许可。需要长时间通信验收时可运行以下回环测试。

```sh
SCOMM_SOAK_DURATION=30m go test ./internal/console -run '^TestSoak$' -v -timeout 33m
```

首版范围为串口、TCP/UDP 及日常收发工具。原版功能参考 [SCOMM 5.15](https://www.cmsoft.cn/resource/103.html)。

