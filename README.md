# batch62-go-game-other-01

模块路径：`gsb/batch62-go-game-other-01`
包名：`task`
实现文件：`input_calibration_profiler.go`
用例目录：`tests/`

## 题面

手柄校准后的输出曲线出现漂移：同一设备两次采样的漂移中心不一样，采集到一半被取消后旧样本还混进下一次校准；死区调到最大值时摇杆推到边缘也没有任何输出；同一设备重复提交完全相同的配置时，生效值没变却把上一代覆盖掉，回退时找不到可用代。范围是模块 gsb/batch62-go-game-other-01 的文件 input_calibration_profiler.go，包名 task，核心类型 InputCalibrationProfiler，负责采样窗口、漂移中心、死区输出曲线与整代配置替换。采样窗口只接受静止输入，窗口满了才计算漂移中心；中心与死区共同决定实际输出，任何一次替换都必须让同一帧输入只经过一代配置。回退用于现场发现曲线不适配时快速恢复上一代，代次只增不减，便于复现问题。

公开接口：NewInputCalibrationProfiler(cfg CalibrationConfig) *InputCalibrationProfiler；Config() CalibrationConfig；BeginCalibration(deviceID string) error；AddSample(deviceID string, x, y int) error；FinishCalibration(deviceID string) (Profile, error)；AbortCalibration(deviceID string) error；SetDeadZone(deviceID string, deadZone int) (Profile, error)；Apply(deviceID string, x, y int) (int, int, error)；Profile(deviceID string) (Profile, bool)；Rollback(deviceID string) (Profile, error)；Generations(deviceID string) int；Stats() CalibrationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 设备标识不能为空；配置中 SampleFrames、MaxDeadZone、MaxAmplitude 任一非正时校准入口返回 ErrInvalidRequest。
2. BeginCalibration 进入采集中；重复开始返回 ErrAlreadyCollecting；采集中已有生效配置时，生效配置保持不变，直到新的提交成功。
3. 采集帧数未满 SampleFrames 时 FinishCalibration 返回 ErrSampleIncomplete 且继续采集；超过 SampleFrames 的 AddSample 返回 ErrSampleWindowFull。
4. AbortCalibration 中断采集，已采样本作废，不参与下一次提交；未在采集中的中断返回 ErrNotCollecting。
5. 漂移中心为全部样本 X、Y 各自算术平均，按四舍五入取整（半值远离零）；样本窗口满后提交为一代新配置，生效值立即替换。
6. 同一设备重复提交未变化的配置只推进代次，生效值不变，仍保留上一代可回退。
7. 输出曲线先减去漂移中心，再按死区处理：偏移绝对值不超过死区时输出零，超过时输出为偏移减去死区并保留符号，最后按 MaxAmplitude 截断。
8. 死区取值不能为负，且不得超过 MaxDeadZone；死区设到上限时仍保留最小输出区间，摇杆推到最大幅度必须产生非零输出。
9. SetDeadZone 以当前生效代的漂移中心生成新代并原子替换，旧代进入可回退位置；设备没有生效配置时返回 ErrNoProfile。
10. Rollback 回到上一代并返回该代配置；没有上一代时返回 ErrNoPreviousGeneration，当前生效配置不变。
11. 快照保存每台设备的当前代、上一代、代次计数与采集状态；恢复后代次继续递增，回退链不得丢失；空载荷或不可识别载荷返回 ErrBadSnapshot 且现有内容不变；Stats 返回设备数、生效配置数、已提交样本数与总代次数。

硬约束：整代配置一次替换，Apply 不得看到中心来自一代、死区来自另一代的混合结果（并发/原子）；采样按帧号顺序追加，中断后窗口清零（顺序/幂等）；采样帧数、死区上限与代次保留数量都按配置执行（上限/预算）。

交回一份样本为 (10,10)、(20,30)、(30,50) 时的漂移中心，死区取 100 时输入 (400,0) 的实际输出，以及死区上限下最大幅度输入的实际输出；同时说明回退后代次与生效值的关系；只做本地实现，所有接口只用标准库。

## 运行方式

```bash
go test ./...
```
