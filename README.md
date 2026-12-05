# batch62-go-safety-sys-01

模块路径：`gsb/batch62-go-safety-sys-01`
包名：`task`
实现文件：`secureboot_db_enroller.go`
用例目录：`tests/`

## 题面

安全启动的变量更新留下三个缺口：一次更新包的前几条证书已经生效、后一条因为格式错误被丢弃，允许库和吊销库因此不一致；吊销库中的条目被后来的更新包删除，已撤销的证书重新可以启动；同一个证书同时出现在允许库与吊销库时，裁决先查允许库并放行。模块 `gsb/batch62-go-safety-sys-01` 的文件 `secureboot_db_enroller.go` 需要实现包名 `task`、核心类型 `SecureBootDbEnroller` 的主密钥、密钥交换密钥、允许库与吊销库四级变量登记，以及启动裁决。

公开接口：NewSecureBootDbEnroller(cfg SecureBootConfig) *SecureBootDbEnroller；Config() SecureBootConfig；Initialize(pk EfiEntry, signature string, timestamp int64) (SecureBootVersion, error)；Apply(update SecureBootUpdate) (SecureBootVersion, error)；Entries(variable string) ([]EfiEntry, bool)；Version(variable string) (int64, bool)；Judge(entry EfiEntry) (SecureBootVerdict, error)；AuthorizedSigners() []string；Stats() SecureBootStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

初始化与变量：
1. 初始化只接受自签的主密钥：属主与指纹非空、类别为证书、签名参数等于主密钥指纹、时刻非负，否则返回 ErrInvalidRequest 或 ErrSignatureMismatch；重复初始化返回 ErrAlreadyInitialized。
2. 初始化后四个变量同时存在：主密钥写入指纹，其余三个变量为空且时刻为零；未初始化前查询变量返回 false，启动裁决返回 ErrNotInitialized；Config 返回构造配置，快照往返一并保留；初始化计入一次主密钥更新。
3. 变量名取 PK、KEK、DB、DBX，大小写不敏感；其他名称返回 ErrUnknownVariable。签名者非空且列入签名列表、条目非空，否则返回 ErrInvalidRequest。
4. 更新时刻必须严格晚于该变量当前时刻，否则返回 ErrStaleUpdate；更新成功时该变量时刻推进到更新包时刻，并返回变量名、时刻与条目数。
5. 条目按指纹去重，同一次更新内的重复条目只计一次；允许库条目数受 MaxAllowedEntries 限制，吊销库受 MaxForbiddenEntries 限制，超限返回 ErrEntryBudget 且整包不生效，非正上限表示不限制。
6. 一次更新必须全部生效或全部不生效；任一条不合法则整包拒绝且时刻不变。
7. 允许库与吊销库只追加，不支持删除：更新包携带删除列表时返回 ErrRemovalForbidden，原条目与时刻保持不变。

签名与裁决：
8. 主密钥更新必须由当前主密钥签名，否则返回 ErrUnauthorizedSigner；主密钥更新替换主密钥库内容，新的主密钥指纹参与后续授权；AuthorizedSigners 按主密钥在前、当前密钥交换密钥在后返回。
9. 密钥交换密钥更新每次只接受一个条目，必须同时带有当前授权密钥与新条目指纹的签名：首次登记由当前主密钥与新密钥双签，轮换由旧密钥与新密钥双签，缺少任一返回 ErrDualSignatureRequired。
10. 允许库与吊销库更新至少需要一个主密钥或密钥交换密钥签名；两个库中的条目不能作为签名者。
11. 启动裁决先查吊销库再查允许库：同一指纹同时出现在两处时按吊销处理；吊销库未命中且允许库命中时允许启动，两处都未命中时拒绝，理由分别为 allowed 与 unknown。

硬约束：一次更新的全部条目同时生效或全部不生效（原子）；吊销库只追加不可删除，变量时刻只前进（单调）；签名者必须属于当前授权集合，密钥交换密钥更新要求新旧双签（授权）；变量条目、时刻、当前密钥、配置与统计必须随快照往返，恢复后旧时刻的更新仍被拒绝（快照/恢复）；每次失败的更新累计拒绝数，Stats 返回更新数、拒绝数、各变量更新数与两个库的条目数；Restore 拒绝空载荷、不可识别或版本不符的载荷，返回 ErrBadSnapshot 且状态不变。

最后说明部分格式错误的更新包前后允许库的条目数、同一证书同时命中两个库的启动结论，以及吊销库删除请求被拒绝后条目是否仍在。

## 运行方式

```bash
go test ./...
```
