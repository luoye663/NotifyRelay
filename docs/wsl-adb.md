# WSL 通过 Windows ADB 调试 Android 真机

适用于手机用 USB 连接 Windows，代码和 Android SDK 放在 WSL 2 的开发环境。本机通过 WSL 的 Windows 互操作直接运行宿主机的 `adb.exe`，无需把 USB 设备转交给 Linux，也无需对局域网开放 ADB 端口。

```text
WSL Gradle → Linux 文件系统中的 APK → Windows 临时目录 → adb.exe → USB → 手机
手机 127.0.0.1:26549 → adb reverse → Windows 127.0.0.1:26549 → WSL 监听端口
```

## 1. 验证连接

在 Windows 上用数据线连接手机，打开 USB 调试，首次连接时在手机上确认此电脑的调试密钥。在 WSL 中执行以下命令。

```bash
source /root/dev-tool/env.sh
type -a phone
phone version
phone devices -l
phone shell getprop ro.product.model
phone shell getprop ro.build.version.sdk
```

本机的 `/root/dev-tool/bin/phone` 只转发参数给 `/mnt/d/Tool/adb-win/adb.exe`。已验证 PJZ110、Android 15、API 35。后续以 `devices -l` 的实时输出为准。设备状态应为 `device`。连接多台设备时，先选择目标，后续安装和端口转发均使用同一序列号。

```bash
export ANDROID_SERIAL='替换为目标设备序列号'
phone get-state
```

换到其他 Windows 机器时，用 PowerShell 的 `(Get-Command adb.exe).Source` 查找路径，在 WSL 中用 `wslpath -u` 转换。若 Windows 端 ADB 位于 Android Studio SDK 的 `platform-tools` 中，按其实际路径修改以下包装器。已有包装器时直接复用。

```bash
mkdir -p /root/dev-tool/bin
cat > /root/dev-tool/bin/phone <<'SCRIPT'
#!/bin/bash
exec /mnt/d/Tool/adb-win/adb.exe "$@"
SCRIPT
chmod +x /root/dev-tool/bin/phone
export PATH="/root/dev-tool/bin:$PATH"
```

## 2. 构建和安装

`/root/dev-tool/env.sh` 设置 JDK 17、SDK、Gradle 缓存和命令路径。每个新终端需要加载一次。Linux SDK 在 `/root/dev-tool/android-sdk`，负责构建。设备命令使用 `phone`，避免 Gradle 的 `installDebug` 或 `connectedAndroidTest` 启动另一套 Linux ADB 服务。

```bash
source /root/dev-tool/env.sh
cd /root/code/notifyrelay-android
./gradlew :app:testDebugUnitTest :app:lintDebug :app:assembleDebug
phone-install app/build/outputs/apk/debug/app-debug.apk
phone shell am start -W -n com.notifyrelay.android.debug/com.notifyrelay.android.MainActivity
```

`phone-install` 先把 APK 复制到 Windows 可读的临时目录，再以 `wslpath -w` 转换文件名，安装完成后删除本次创建的副本。直接传入 `/root/...` 时 Windows 进程可能找不到文件。若缺少包装器，可在 WSL 中使用以下等价脚本，临时目录按当前 Windows 用户解析。

```bash
(
  set -eu
  win_temp=$(powershell.exe -NoProfile -Command '[IO.Path]::GetTempPath()' | tr -d '\r')
  tmp=$(mktemp --suffix=.apk "$(wslpath -u "$win_temp")/NotifyRelay-XXXXXX")
  trap 'unlink "$tmp"' EXIT
  cp app/build/outputs/apk/debug/app-debug.apk "$tmp"
  phone install -r -t "$(wslpath -w "$tmp")"
)
```

`-r` 覆盖同签名应用并保留数据，`-t` 允许安装测试包。若命令停在安装阶段，查看手机上的安装确认页，核对包名后操作。测试包名为 `com.notifyrelay.android.debug.test`。首次配对时留意系统通知权限提示。

## 3. 通过 USB 访问 WSL 测试服务

只做真机调试时，测试服务可以只监听 WSL 回环地址。先确认没有占用调试端口和已有转发。以下命令使用独立测试库。服务端仓库中已有可执行的 `dist/notifyd` 时可以跳过构建。

```bash
source /root/dev-tool/env.sh
cd /root/notifyrelay
phone reverse --list
ss -ltn | grep -E ':(26548|26549)\b' || true
make build
umask 077
test_dir=$(mktemp -d /root/dev-tool/notifyrelay-test.XXXXXX)
APP_AGENT_SOCKET="$test_dir/agent.sock" ./dist/notifyd serve --bind 127.0.0.1:26548 --data-dir "$test_dir"
```

为 26548 的面板配置[手机信任的 HTTPS 入口](deployment.md#反向代理nginx)，通过该域名打开控制台并初始化。在系统设置中启用原生推送。为同机 Agent 开启推送能力，TCP 公网地址填入 `127.0.0.1:26549`，按[同机接入](agents.md#二进制)使用本次临时套接字和独立数据目录启动 Agent，设置 `APP_PUSH_BIND=127.0.0.1:26549`。在第二个 WSL 终端执行以下命令。

```bash
source /root/dev-tool/env.sh
phone reverse --no-rebind tcp:26549 tcp:26549
phone reverse --list
```

第一个端口是手机端口，第二个是 Windows 宿主机端口。手机通过 HTTPS 获取节点目录，再通过 ADB 转发访问节点的 TCP 端口。创建「NotifyRelay 客户端」通道，生成配对码并扫描，控制台显示在线后测试发送，点击通知并核对已读状态。NRP/2 通过 ADB 透传 TLS。设备在线后检查协商版本，配对码不要写入共享日志。

## 4. 调试与故障排查

先在手机「设置 → 连接日志」打开「仅看异常」。如果失败在 TCP 连接阶段，检查设备端映射、Windows 到 WSL 的端口转发和服务端推送开关。若 TCP 已连通，再按日志检查 TLS 公钥指纹、证书时间或设备绑定。需要前后文时取消筛选，点击「复制日志」。

```bash
pkg=com.notifyrelay.android.debug
pid=$(phone shell pidof "$pkg" | tr -d '\r')
if [ -n "$pid" ]; then phone logcat --pid="$pid" -d -t 100; fi
phone shell dumpsys activity services "$pkg"
phone shell dumpsys package "$pkg" | grep POST_NOTIFICATIONS
phone shell run-as "$pkg" ls databases
```

| 现象 | 检查方法 |
|---|---|
| `unauthorized`、`offline` 或无设备 | 先在 Windows 执行同一份 `adb.exe devices -l`。解锁手机确认 USB 调试授权，检查数据线、驱动和 USB 调试开关 |
| `Exec format error` | 用 `cmd.exe /c ver` 检查 WSL Windows 互操作，确认 Windows 分区已挂载 |
| Windows 可见设备，WSL 看不到 | 比较 `phone version` 与 `type -a adb`，确认正在调用 Windows 版本 |
| 能安装，手机连不上推送 | 在 WSL 用 `ss -ltn` 检查监听，再在 Windows PowerShell 用 `Test-NetConnection 127.0.0.1 -Port 26549` 检查回环转发，最后检查 `phone reverse --list`。USB 重连后可能需要重新转发 |
| 端口已转发但配对失败 | 核对手机地址、端口、配对码有效期及服务端开关。已绑定设备可从设置刷新节点目录 |
| 设备拒绝 ADB 授权命令 | 使用应用内正常权限申请流程，在手机上确认相应权限。无需关闭系统安全功能 |

## 5. 收尾

只移除本次新增的映射。保留已有设备、转发、业务库与其他应用数据。

```bash
phone reverse --remove tcp:26549
phone reverse --list
```

若额外运行二维码自动化测试，按同样方式移除本次创建的 `tcp:26550`。在测试控制台撤销测试绑定，在手机移除对应的测试数据，再关闭独立服务。正式部署时使用手机真正可达的主机和端口重新配对。
