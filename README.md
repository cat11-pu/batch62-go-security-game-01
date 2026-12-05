# batch62-go-game-render-06

模块路径：`gsb/batch62-go-game-render-06`
包名：`task`
实现文件：`flare_occlusion_planner.go`
用例目录：`tests/`

## 题面

镜头光晕在运行中出现异常：光源被场景挡住后，光晕链条整条消失，随后又整体亮起；光源换到画面边缘时，链条剩余元素的位置跳变；多个光源同帧出现时，元素数量随登记顺序变化，超出本帧预算后尾部的光晕被无声丢弃。这些现象让遮挡切换出现闪烁，也让同一段画面在不同机器上得到不同元素数量。需要在模块 `gsb/batch62-go-game-render-06` 的文件 `flare_occlusion_planner.go` 中实现包名 `task`、核心类型 `FlareOcclusionPlanner` 的镜头光晕规划，负责光源登记、屏幕投影分类、遮挡采样累计、可见度换算、元素链生成与单帧上限裁剪。

公开接口：NewFlareOcclusionPlanner(cfg FlareConfig) *FlareOcclusionPlanner；Config() FlareConfig；SetCamera(cam Camera) error；RegisterLight(spec LightSpec) error；RemoveLight(id string) error；BeginFrame(frame uint32) error；Project(lightID string) (FlareProjection, error)；SubmitOcclusion(lightID string, depths []float64) error；BuildFrame() (FlareFrame, error)；Stats() FlareStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 光源标识不能为空，基础强度不能为负，非法登记返回 ErrInvalidRequest；重复登记返回 ErrLightExists，移除未登记光源返回 ErrLightNotFound；移除后不再参与后续帧。
2. 相机视场角必须在 0 到 180 度之间，宽高比为正，位置与朝向不能重合，上方向不能与朝向共线；非法相机返回 ErrInvalidRequest；未设置相机时投影返回 ErrInvalidRequest。
3. 帧号必须严格递增且从 1 开始，回退或重复返回 ErrFrameOrder；开新帧清空上一帧采样与元素链，已提交帧号保留。
4. 投影把光源变换到归一化屏幕坐标，深度取光源在相机朝向上的投影长度：朝向之前为正，之后为背后；任一维超出负一到一为边缘，否则为屏内；背后光源不按屏幕坐标投影。
5. 遮挡采样必须按配置的固定采样点顺序提交，数量不符返回 ErrInvalidRequest，未登记光源返回 ErrLightNotFound；同一光源同一帧重复提交以后一次为准；屏内与边缘光源未提交采样就构建返回 ErrNoOcclusionSamples。
6. 可见度由采样深度与光源深度比较得出：采样深度小于光源深度记为命中，可见度等于一减命中比例。
7. 元素链沿光源屏幕位置到屏幕中心的轴线生成，第 i 个元素位置为屏幕中心加上光源屏幕位置乘以配置因子；元素按轴向距离升序排列，距离等于一减去因子绝对值乘以光源到中心的屏幕距离，同距离按序号升序。
8. 每个元素强度等于基础强度乘以可见度再乘以该元素权重；可见度为零时只保留链首元素且强度为零，用于连续淡出。
9. 单帧每个光源的元素数量受 MaxElementsPerFrame 限制，超出按排序结果只保留前若干条；非正上限不限制。
10. 同一帧重复构建返回相同的光源顺序、元素顺序与强度；构建成功才推进帧号，失败保留已提交帧号。
11. 光源位于相机背后时可见度为零且元素链为空，不按屏幕坐标投影；投影落在屏幕外的光源按边缘裁剪切分，不丢弃。
12. 快照保存相机、光源、帧号、当前采样、上一帧元素链与统计；恢复后帧号不得回退，损坏载荷返回 ErrBadSnapshot 且状态不变；统计返回光源数、已提交帧数、最后帧号与元素总数。

硬约束：帧提交要么完整替换上一帧结果要么完全保留，不出现半帧（原子）；元素链按轴向距离与元素序号稳定排序，同一输入结果一致（确定性/顺序）；单帧元素数量有上限，超限只裁剪尾部（上限/预算）；相机、光源与采样随快照往返（快照/恢复）；登记、投影、采样、构建与快照必须互斥（并发）。

请交回一次部分遮挡下的元素强度序列、单帧上限前后的元素数量，以及快照恢复后继续构建的帧号与链首位置。

## 运行方式

```bash
go test ./...
```
