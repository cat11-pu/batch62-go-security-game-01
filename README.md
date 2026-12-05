# batch62-go-game-render-04

模块路径：`gsb/batch62-go-game-render-04`
包名：`task`
实现文件：`exposure_histogram_driver.go`
用例目录：`tests/`

## 题面

场景从暗处切到亮处时曝光一次跳过头，连续几帧又在上下限之间来回撞；把亮度直方图清空后重新测光，曝光会被当成全黑场景直接推到最高，统计里的空测量次数也从零开始累计。跳帧之后适应量只按一帧推进，画面亮度总要慢好几拍才追上；同一段跳帧输入两次测光得到的步长也不一致。范围是 `gsb/batch62-go-game-render-04` 的 `exposure_histogram_driver.go`，包名 `task`，核心类型 `ExposureHistogramDriver`，负责样本分箱、目标分位取值、目标曝光换算、按帧差适应和上下限约束。

公开接口：NewExposureHistogramDriver(cfg ExposureConfig) *ExposureHistogramDriver；Config() ExposureConfig；AddSample(luminance float64) error；AddSamples(values []float64) error；SampleCount() int；Histogram() []int；ClearHistogram()；Measure(frame int) (ExposureState, error)；Exposure() float64；State() ExposureState；Stats() ExposureStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 分箱数必须为正，目标亮度必须为正，目标分位落在零到一之间，适应比例与单帧步长必须为正，曝光下限不得大于上限；配置非法时各操作返回 ErrInvalidConfig。
2. 样本亮度必须是零到一之间的有限值，负数、超过一或非有限值返回 ErrInvalidSample；一次提交多个样本时任何一个非法都不改变直方图。
3. 样本按固定分箱计数，亮度等于一时落入最后一箱；直方图与样本计数只反映当前测量窗口。
4. Measure 要求帧号严格递增，回退返回 ErrFrameOrder；成功测量后清空当前窗口的直方图与样本计数，累计样本数保留在统计里。
5. 目标分位按累计计数取值，取第一个累计计数超过目标名次的箱；该箱的代表值取箱中心，目标曝光等于目标亮度除以代表值。
6. 目标分位落在分箱边界时取上侧分箱的代表值，不取下一个箱之前的下侧值。
7. 适应量按本次帧号与上次测量帧号的差值一次推进，差值乘以适应比例后封顶为一，不对同一段帧差逐帧循环。
8. 同一帧号重复推进不重复叠加适应量，曝光保持不变并返回帧号错误。
9. 单帧曝光变化受 MaxStep 限制，触限时按边界步长推进并记一次步长触限。
10. 最终曝光值夹在上下限内，触限后保持边界值并记一次上下限触限；目标曝光本身不单独夹取。
11. 直方图全零时保持上一曝光，不把空窗口解释为最低亮度，也不记入有效测光。
12. 快照保留直方图、曝光值、上次测量帧号、最近状态与统计；恢复后下一次测量按保存的帧号计算帧差；Restore 拒绝空载荷、无法识别的载荷或配置不一致的载荷并返回 ErrBadSnapshot，现有状态保持不变。

硬约束：曝光只随严格递增的帧号推进，帧号回退直接拒绝（确定性/帧序）；单次适应量与曝光值都夹在上下限内，触限后保持边界值（上限/预算）；直方图分箱、当前曝光与上次测量帧号必须随快照往返（快照/恢复）。

请交回跳帧后的一次适应量、步长触限与上下限触限的次数，以及快照恢复后继续测光的曝光值。

## 运行方式

```bash
go test ./...
```
