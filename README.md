# Velsonic

Velsonic 是一个面向 Go 应用的纯 Go 音频播放引擎，负责将解码后的 PCM 渲染到音频设备。它不依赖 CGO、特定解码器或 UI 框架。

**优先支持 Windows，公共 API 尚未冻结。** 使用 `go get github.com/YHQY-Dev/velsonic@v0.3.0` 安装核心模块。由 v0.1.0 升级时，如需保留原有重采样滤波特性，请显式设置 `Quality: velsonic.High`。

v0.3.0 新增 `NewEngineAsync` 和 `WaitStarted`。`Balanced` 升采样从 v0.2.0 的四点三次插值改为八点 Lanczos-4，输出样本会有变化。

播放引擎通过 `Device` 接入输出端，支持 Windows 的 WASAPI 共享与独占模式。可选的 `native` 模块提供实验性的 Linux ALSA 和 macOS Audio Queue 输出。以上后端面向 amd64 / arm64，跨平台测试可使用模拟设备。

## 功能

- `velsonic`：一个 `Engine` 管理一条设备时间线。多个 `Player` 独立读取、预缓冲、重采样和应用声道矩阵及 ReplayGain，输出端只混合已就绪的帧。支持暂停、恢复、停止、平滑音量调节和可选的帧级定位。
- `velsonic/wasapi`：枚举输出设备，以事件驱动方式提交音频，通过 `IAudioClock` 和队列余量跟踪呈现进度，支持跟随默认设备或指定端点。
- `velsonic/manual`：用 `Pull` 提交混音结果，用 `Advance` 单独推进已呈现帧数。无需声卡或定时器，可模拟输出延迟和设备故障。
- `velsonic/analysis`：计算综合响度、波形包络和单声道频谱，无需创建播放器或打开设备。

## 职责边界

| 组件 | 负责什么 |
|---|---|
| 解码器（如 Velora） | 解析文件与码流，还原原始 PCM，处理单轨编码延迟、尾部填充、索引和定位，读取标签 |
| Velsonic | 处理 PCM、调度播放、管理设备输出和呈现时钟，负责跨轨衔接、增益与音频分析 |
| 应用（如 Velodya） | 打开和释放输入，管理网络、缓存、播放队列、用户偏好与界面，决定播放哪一首 |

应用负责将解码器接入 `Source`。Velsonic 借用音源，不关闭底层文件。阻塞输入须提供 `Options.Interrupt`，同时唤醒读取、定位和预读，并保持取消状态直到引擎调用返回的释放函数。`Player.Stop` 或 `Engine.Close` 返回后，应用才能复用或释放游标。

## 接入播放器

下面的函数接收已启动的引擎和应用持有的**有界读取**音源，等待一首曲目播放完毕。`Changes()` 是合并通知，不是逐帧进度流；通道关闭时也要检查最终状态。若由 UI 控制切歌，可在其他 goroutine 调用 `Stop()`，不要在解码器回调里调用播放器控制方法。

```go
// import "github.com/YHQY-Dev/velsonic"
func playOne(e *velsonic.Engine, src velsonic.Source) error {
    p, err := e.NewPlayer(src, velsonic.Options{})
    if err != nil { return err }
    defer p.Stop()
    if err := p.Play(); err != nil { return err }
    for {
        st := p.Status()
        switch st.State {
        case velsonic.Ended:
            return nil
        case velsonic.Failed:
            return st.Err
        case velsonic.Stopped:
            return velsonic.ErrStopped
        }
        <-p.Changes()
    }
}
```

`engine.Format()` 返回固定的逻辑输出格式。源与设备声道数或布局不一致且未提供矩阵时，`errors.Is(err, velsonic.ErrMatrixRequired)` 和 `errors.Is(err, velsonic.ErrFormat)` 均为真。比如设备布局为 `FL FR`，解码器只报告双声道时，**仅当应用确认输入顺序也是左、右**，才传入 `velsonic.Options{Matrix: [][]float64{{1, 0}, {0, 1}}}`。矩阵每行对应一个输出声道，每列对应一个输入声道。

## Windows 输出

```go
device, err := wasapi.Open("") // 跟随系统默认多媒体输出
if err != nil {
    return err
}
engine, err := velsonic.NewEngine(device)
if err != nil {
    return err
}
defer engine.Close()
```

- `wasapi.Devices()` 返回当前活动输出端点。用 `device.Switch(id)` 切到指定端点，`device.Switch("")` 恢复跟随默认设备。默认端点每 500 ms 检查一次，不修改系统设置。
- `device.Format()` 在引擎生命周期内固定。音源声道数或布局与其不同时须提供 `Options.Matrix`。共享模式下，切换后的设备格式差异由 Windows 转换。独占模式要求目标端点支持原格式。`device.Info()` 报告最近启动的端点、缓冲帧数、驱动延迟和 MMCSS 状态。
- 设备失效时保留尚未确认呈现的帧，按原选择策略重连，约 5 秒仍未恢复则结束引擎并通过 `Engine.Close()` 返回错误。指定端点不会自动改播到其他声卡。切换或断开可能短暂停顿；若末次时钟不可读，少量音频可能重复。
- 默认测试不打开声卡。在 Windows 上设置 `VELSONIC_WASAPI_TEST=1` 再运行 `go test ./test -run TestWASAPISilent -count=1 -v`，可用静音 PCM 验证真实设备播放和切换。

普通共享输出在适合的设备上（默认周期 10～20 ms，缓冲大于 1.5 且不超过 2.5 个周期），空设备启动时预填约 1.5 个周期，所有播放器的尾帧呈现完毕后可将空闲静音缩至约 1.25 个周期。设备启动时若已有活跃播放器或需要重放的帧，仍使用完整缓冲。启动阶段在事件之间额外读取一次硬件时钟，不提前报告进度。进入持续播放后恢复填满设备缓冲；若事件到来时发现缓冲已空，本次连接不再缩短预填。该策略不用于独占或 `OpenLowLatency`。

共享模式在所有播放器都暂停、停止或结束，且最后一帧有效 PCM 已呈现后，等待 250 ms 再挂起设备流。挂起期间保留设备和时钟，每秒检查一次设备状态；播放或定位会唤醒输出。独占模式不挂起。共享输出为未呈现数据预留 125 ms（至少 4096 帧），不改变播放器的解码缓冲配置。

需要最短共享周期时可显式选择 `wasapi.OpenLowLatency(id)`（Windows 10 或更高版本）。它使用 `IAudioClient3` 请求端点支持的最短周期，启动成功后可读 `Info().PeriodFrames`。设备不支持时启动报错，不自动降级。周期可能与普通模式相同，也可能让同一端点的其他应用增加 CPU 消耗；默认仍建议 `Open`。设置 `VELSONIC_WASAPI_TEST=1 VELSONIC_WASAPI_LOW_LATENCY=1` 后运行 `go test ./test -run '^$' -bench 'SharedStart/(native|low)$' -benchtime=10x` 对照测量。

若应用始终使用固定的双声道混音格式，可用 `wasapi.OpenStereo("", 48000)` 跳过端点格式探测，按 `FL FR` 打开共享输出。此时设备错误在 `NewEngine` 返回，实际端点格式可能由 Windows 转换。需要按系统混音格式处理时仍用 `Open`。建议让同一 `Engine` 跨曲目运行，避免每次切歌重新打开设备。

若希望设备初始化与首曲预缓冲并行，用 `velsonic.NewEngineAsync(device)` 替换 `NewEngine`。成功返回后立即注册播放器并调用 `Play`，随后检查 `engine.WaitStarted()`。它只确认设备启动，不表示声音已经呈现。启动失败时引擎自动关闭，应用仍需提供可中断音源。`Close` 会等待设备启动调用退出；普通接入仍推荐同步的 `NewEngine`。

### 独占模式

用以下调用替代 `wasapi.Open("")`。`OpenExclusive` 仅探测格式；`NewEngine` 才申请独占，可能影响其他应用的声音。使用完毕调用 `Engine.Close()` 释放设备。

```go
device, err := wasapi.OpenExclusive("", wasapi.ExclusiveOptions{
    SampleRate: 48000, ChannelMask: 3, // FL FR
    Encoding: wasapi.PCM16,
})
```

- `Encoding` 支持 `Float32`、`PCM16`、`PCM24`、`PCM24In32`、`PCM32`。`Period` 为零时用驱动默认周期。独占输出按整缓冲事件写入，遇到对齐要求时重建客户端。
- 不自动切换编码或退回共享模式。可用 `errors.Is` 区分 `wasapi.ErrUnsupported`、`wasapi.ErrBusy`、`wasapi.ErrExclusiveDisabled`。引擎内部始终是 `float32`，整数输出在末端舍入、饱和，不保证逐位无损。
- 共享测试开关只额外探测独占格式。确认可以临时占用声卡后，设置 `VELSONIC_WASAPI_EXCLUSIVE_TEST=1`，运行 `go test ./test -run TestWASAPIExclusiveSilent -count=1 -v`。可通过 `VELSONIC_WASAPI_ENDPOINT` 指定端点。

## Linux 与 macOS 输出

`github.com/YHQY-Dev/velsonic/native` 是独立 Go 模块（未随核心 v0.3.0 发布），要求 Go 1.25+，通过 `purego` 加载系统库。核心模块和 Windows 后端不引入这项依赖。

```go
// import "github.com/YHQY-Dev/velsonic/native"
device, err := native.Open("", 48000)
if err != nil { return err }
engine, err := velsonic.NewEngine(device)
if err != nil { return err }
defer engine.Close()
```

- `Open` 校验参数，`NewEngine` 才实际打开设备。输出为交错 float32 双声道，采样率为 8000–192000 Hz，系统可转换到硬件采样率。
- Linux 需要 `libasound.so.2`，空名选择 `default`，也可以指定 ALSA PCM 名。按已写帧数减播放延迟计算进度，短写时保留未提交的样本。
- macOS 仅支持默认输出（空名）。根据 Audio Queue 时间戳推进进度，缓冲区回收只表示可以再次写入。
- 暂不提供运行中切换或自动重连。设备报错、时钟中断或连续 3 秒无进展时，应用应检查引擎错误并重新打开设备，不应当作自然结束。

## 音频处理与分析

`Options.Quality` 只影响采样率转换。同采样率绕过滤波器，不影响声道矩阵、增益等处理。定位后复用缓冲内存和只读系数，不复用上一段的样本、相位或均衡器状态。

- `velsonic.Balanced`（零值）：升采样使用八点 Lanczos-4，降采样使用较短的 Kaiser 窗 sinc。优先降低计算量，升采样时高频有衰减和镜像。
- `velsonic.High`：双向使用 v0.1.0 的 Blackman 窗 sinc。希望保持原有滤波特性时显式选择此档。44.1 → 48 kHz 的 18 kHz 单频测试中，Balanced 和 High 的基频增益分别约为 −1.18 dB 和 −0.00002 dB；这是单个测点，不代表整个频带。

- `Options.Equalizer` 接收最多 32 个 `EQBand{Frequency, Q, GainDB}`，中心频率以 Hz 为单位，低于设备采样率的一半。工作线程在重采样后处理，跨轨保留滤波历史，定位时重置。
- `engine.SetLimiter(velsonic.Limiter{Ceiling: 0.95, Release: 100*time.Millisecond})` 在混音后按帧联动各声道限制样本峰值，不引入前瞻延迟，也不估算真峰值。传入 `velsonic.Limiter{}` 关闭。均衡和限幅默认都关闭。
- `analysis.NewSpectrum(n)` 创建可复用的 Hann 窗 FFT，`n` 为 8 至 65536 的二次幂。`Amplitudes(dst, pcm, channels, channel)` 从交错 PCM 中选择一个声道，输出 `n/2+1` 个线性幅值，第 `k` 个频点对应 `k*采样率/n` Hz。

## 播放与进度

- `BufferFrames` 以输出帧计，默认预留 100 ms。单个已知时长的短音源可少分配，但不低于指定预缓冲量，实际结束只认读取结果。持续播放按剩余空间分批补充，最长批次为 50 ms；需要频繁取数的小缓冲仍按实际容量和水位缩短批次。
- `NewEngine(device)` 启动设备，`engine.NewPlayer(source, options)` 创建播放器。`Play` 异步预缓冲或恢复，`Pause` 停止提交新帧，`Stop` 永久注销该播放器。暂停或停止不会清空其他播放器共享的设备队列。
- `Status().Position` 只跟随实际呈现的有效音频。静音样本计时，欠载补零不计时。`Changes()` 合并状态通知，收到后读取 `Status()`；异步处理时核对 `Generation`，只在当前操作进入 `Ended` 时自动切歌。
- 单音源实现 `Seeker` 时可用 `SeekFrame`。返回 `nil` 只表示已受理；调用会先中断并等待上一轮工作线程退出，实际定位异步执行。从 `Idle` 定位也会启动播放。定位重建处理管线，保留暂停状态；旧音频呈现完毕且定位成功后才显示新位置。定位失败不从未知位置恢复。
- `Options.Following` 接收预先确定的连续音源，要求独立游标、相同采样率、声道数和布局。引擎预读下一轨首块，跨轨共享滤波器和时钟。进度按整段累计，暂不支持跨轨定位。

### 动态切歌

下一首尚未确定时，给它单独创建 `Player`，调用 `next.Prepare()` 在暂停状态预读。通过 `Changes()` 检查 `Status().Ready` 和错误，随后调用 `current.Chain(next)`，不要再在 `current` 的 `Ended` 回调中启动下一首。

- 上一首正常读完且缓冲耗尽后，下一首可以直接填充本次输出剩余的帧。两首可用不同采样率，各自的进度与结束仍以设备呈现为准。若下一首未就绪或源未及时返回 EOF，可能出现空隙。需要跨轨共享滤波历史时使用 `Following`。
- 同一引擎内可以替换后继，`current.Chain(nil)` 撤销尚未执行的衔接。`ErrChain` 表示状态不允许或切换点已过。定位任一播放器、手动播放或暂停下一首都会使原挂接失效。不会撤回已经提交的帧。
- `Chain` 不转移所有权，错误不会触发衔接。应用仍需对每个播放器调用 `Stop` 并释放游标。

## PCM 约定

- 输入为交错 `float32`，`1.0` 表示满幅参考，允许超出 `[-1, 1]`。播放和分析在处理前将 NaN 和无穷值按单个样本置零；矩阵及重采样、均衡和最终混音转为 `float32` 时溢出的样本也输出零。每个音源的采样率和声道数固定，未知布局不推断扬声器位置。
- 读取按样本值计数，长度、定位和进度按源帧计数。`TotalFrames == -1` 表示未知，`0` 表示已知为空；定位能力单独判断。
- 先消费有效数据，再处理同次返回的错误。半帧可跨读取补齐，不能跨音源拼接。正常 EOF 后须等有效音频呈现完毕才算自然结束；停止、取消和失败不触发自动切歌。

## 开发验证

Windows 共享输出测试（静音 PCM，单独运行）：

- `VELSONIC_WASAPI_PROFILE=60s go test ./test -run '^TestPlaybackProfile$' -count=1 -v`：记录格式探测、设备启动、首次回调、首次呈现进度、进程 CPU 消耗及周期计数。`clockOnly` 是无新 PCM 的回调数；`largestRefill` 达到设备容量可能意味着设备缓冲耗尽，与播放器 PCM 欠载不同。加 `VELSONIC_WASAPI_PAUSED=1` 测暂停。相隔超过 1 ms 的读取计为新批次，不等同于线程唤醒次数。用独立进程交替测量，不要同时开 CPU 采样。可用 `VELSONIC_PROFILE_PIN=1` 固定当前默认端点，或 `VELSONIC_PROFILE_NATIVE=1` 将源采样率设为设备采样率，分别排查默认设备轮询和重采样开销。渲染线程周期只统计初始设备线程，测试期间不要切换设备；周期数不等于 CPU 时间。
- `VELSONIC_WASAPI_TEST=1 go test ./test -run '^$' -bench 'SharedReuse|SharedResume' -benchtime=20x`：分开测热设备连续换曲、预加载、暂停 120 ms 后恢复和暂停 450 ms 后恢复。指标是首次观察到的呈现进度，不代表扬声器实际发声时间。
- `VELSONIC_WASAPI_LIFETIME=1 go test ./test -run '^TestSharedLifetime$' -count=1 -v`：重复打开、观察默认端点并关闭，检查句柄和 goroutine 是否持续增长。
- `VELSONIC_WASAPI_SOAK=2h go test ./test -run '^TestSharedSoak$' -timeout=125m -count=1 -v`：检查呈现进度、欠载和资源趋势。可设为 10 秒至 24 小时，超时须相应延长。

核心模块从 Go 1.22 起可用。默认测试不打开声卡，生产构建无需 CGO。

```sh
go vet ./...
go test -shuffle=on ./...
go test -run='^$' -bench=. -benchmem ./...
```

根目录的 `go test ./...` 不包含嵌套模块。在 `native/` 中单独运行 `go test ./...`。Linux 可设置 `VELSONIC_ALSA_NULL_TEST=1` 验证 libasound 的虚拟设备；Linux 或 macOS 设置 `VELSONIC_NATIVE_TEST=1` 会打开默认设备播放约半秒静音 PCM。

Linux 和 macOS 的核心与 `native` 竞态测试由 GitHub Actions 在对应系统上原生执行，不交叉编译 Race 程序。Linux CI 使用 ALSA `null`，macOS CI 检查系统库符号并模拟队列时钟，两者都不验证物理声卡。

[CI](.github/workflows/ci.yml) 在 Windows、Linux 和 macOS 上测试，另做 Windows ARM64 交叉构建。稳定性检查覆盖单核与多核并发控制、模拟一周的呈现时钟、定位换算和跨轨分块模糊测试。覆盖率与基准结果写入 Actions 任务摘要，不作为真机播放验证。

[发布记录](docs/release/) · [Apache-2.0 许可证](LICENSE) · [代码来源与署名](NOTICE)
