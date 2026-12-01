# batch54-go-app-cache-06 / cache_negative_cache

模块路径：`gsb/batch54-go-app-cache-06`
包名：`task`
实现文件：`cache_negative_cache.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-06` 导入实现）

## 题面

周三凌晨的缓存看板上，一个不存在的商品键把回源流量推高十倍：源站第一轮返回 502，键却被写成确认不存在；另一条曲线里只回过一次源就建了负缓存；运营补录商品后，读接口仍坚持商品不存在。问题都绕开同一条规则：连续两次回源确认不存在才能建负缓存，源站错误不能算数。模块 gsb/batch54-go-app-cache-06 的 cache_negative_cache.go，包名 task，类型 CacheNegativeCache。关键方法签名保持如下：

NewCacheNegativeCache(cfg NegativeCacheConfig) *CacheNegativeCache
Config() NegativeCacheConfig
SetNow(now time.Time)
Read(key string) (ReadResult, error)
RecordOriginMiss(key string) (KeyRecord, error)
RecordOriginError(key, reason string) (KeyRecord, error)
RecordOriginHit(key, value string) (KeyRecord, error)
WriteKey(key, value string) (KeyRecord, error)
KeyStatus(key string) (KeyRecord, bool)
ConfirmCount(key string) int
PurgePrefix(prefix string) (int, error)
ExpireNegative(now time.Time) (int, error)
Stats() NegativeCacheStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 读从未观察的键返回未知并要求回源，不建条目；ConfirmCount 为零、KeyStatus 无记录；空白键 ErrInvalidKey。
2. 第一次回源未命中置待确认，计数一、记首次未命中时刻；此时读仍要求回源，不得建负缓存。
3. 保留期内第二次连续未命中才建负缓存：状态负缓存、计数二、到期为当前加三十秒；此后读直接返回确认不存在。
4. 源站错误或超时只累加错误次数，不改状态、不加确认计数；待确认键经历错误后下一次未命中仍可完成第二次确认；只有错误没有未命中的键永不进入负缓存。
5. 源站回源命中置正缓存并保存取值，清除待确认或负缓存痕迹；负缓存期间回源命中时确认计数是否保留由实现约定，但不得返回确认不存在。
6. 写入同键新值把负缓存换成正缓存，后续读返回新值，负缓存条目数下降。
7. 负缓存命中不延长到期；到期的读取当场作废并回未知，不等清理；ExpireNegative 批量清理到期条目返回条数，待确认不受影响。
8. 两次确认之间键被写入新值后，确认计数从零还是延续由实现约定，但不得据此建立新负缓存。
9. 确认计数保留十分钟：第二次未命中距首次超过保留期时按第一次重计，状态仍是待确认。
10. 负缓存到十万条后新的第二次确认返回 ErrNegativeLimit，键保持待确认；键总数到一百万后新键未命中或写入返回 ErrKeyLimit；Stats 给出总数与各状态数。
11. 按前缀清理只清负缓存并返回条数，不动正缓存与待确认；被清理前缀的首次读落到什么状态由实现约定，但不得返回确认不存在。
12. 快照保存状态、确认计数、首次未命中时刻、负缓存到期与错误次数；恢复后状态与到期不失真；损坏 ErrBadSnapshot 且条目不变。硬性约束：两次连续确认是唯一入口，错误与超时绝不计数；负缓存有效期固定三十秒，命中不续期；读、登记、写入、清理同一临界区，确认计数最多累加到二，不能跳过待确认，待确认只能由未命中推进；负缓存十万、键一百万、确认保留十分钟是硬上限，超限只能拒绝不能挤掉已有负缓存。交付时分别写清“错误不算确认”和“到期立即失效”，再给一条负缓存被写入覆盖后的读路径，并说明按前缀清理为何不影响正缓存，以及确认计数为何只保留十分钟。

## 运行方式

```bash
go test ./...
```
