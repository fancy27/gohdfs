# gohdfs 深度安全检查报告

> **审计日期**: 2026-07-18
> **项目版本**: `github.com/fancy27/gohdfs` (forked from `colinmarc/hdfs`)
> **Go 版本**: 1.19.2
> **审计范围**: 全量代码审查（~50 个源文件），包括 `internal/rpc/`、`internal/transfer/`、`internal/sasl/`、`cmd/hdfs/`、`hadoopconf/` 及核心 API 层

---

## 总体概览

| 严重程度 | 数量 | 关键影响 |
|---------|------|----------|
| 🔴 严重 | 12 | 进程 panic、连接泄漏、数据竞争、协议流损坏 |
| 🔴 高   | 7  | 连接 hang、身份标识可预测、数据静默丢失 |
| 🟡 中   | 11 | 无限重试、内存泄漏、测试覆盖不足 |
| 🟢 低   | 15 | Go 版本过旧、废弃 API 使用、代码规范 |
| **合计** | **45+** | |

---

## 🔴 严重漏洞

### CRIT-1: FileReader/FileWriter 所有可变字段无锁 — 并发写 = 数据竞争

- **文件**: `file_reader.go:19-32`， `file_writer.go:25-34`
- **行号**: FileReader：`blocks`、`blockReader`、`offset`、`readdirLast`、`closed`；FileWriter：`blockWriter`、`deadline`
- **描述**: `FileReader` 和 `FileWriter` 的每个可变字段被 `Read()`、`Seek()`、`Close()`、`Readdir()`、`Write()`、`Flush()` 在**没有任何 `sync.Mutex` 保护**下并发读写。任何并发的 Read+Seek 或 Read+Close 都是**确定性数据竞争**，可能导致 panic（nil 解引用）、静默数据损坏或读取到错误数据。
- **复现**: 两个 goroutine 共享一个 `FileReader`，一个调用 `Read`，另一个调用 `Seek`，`f.offset` 会无锁竞争写入。
- **修复**: 为所有可变状态添加 `sync.Mutex` 保护，或在文档中严格声明不允许并发使用。

---

### CRIT-2: Client.defaults / Client.encryptionKey 缓存无锁

- **文件**: `defaults.go:42-57`、`client.go:310-325`
- **行号**: defaults.go:42-57 的 `fetchDefaults()`，client.go:310-325 的 `fetchDataEncryptionKey()`
- **描述**: 两个缓存字段使用"检查-nil → 获取 → 赋值"模式，**没有任何同步原语**。多个 `FileReader`/`FileWriter` 从同一 `Client` 创建时触发数据竞争。可能导致读取损坏的加密密钥。
- **修复**: 使用 `sync.Mutex` 或 `sync.Once` 保护懒加载初始化。

---

### CRIT-3: ChecksumReader.readChecksum() 连接泄漏

- **文件**: `internal/transfer/checksum_reader.go:69-95`
- **行号**: 74（拨号），94（return 前未关闭）
- **描述**: `readChecksum()` 函数在 line 74 通过 `DialFunc` 建立 TCP 连接 `conn`，但**在所有路径上都从未调用 `conn.Close()`**。无论是成功还是错误返回，连接句柄都被丢弃而不关闭。每次调用 `ReadChecksum()` 泄漏一个 TCP 连接。
- **修复**: 在 `readChecksum` 函数的所有返回路径前添加 `defer conn.Close()`。

---

### CRIT-4: BlockReader 每次故障转移泄漏一个连接

- **文件**: `internal/transfer/block_reader.go`
- **行号**: 97-101（stream 失败 → nil），225（`br.conn = conn` 覆盖）
- **描述**: 当 `stream.Read()` 返回非 EOF 错误时，line 100 设置 `br.stream = nil` 并继续到下一轮重试。新一轮 `connectNext()` 在 line 225 执行 `br.conn = conn`（新连接），**旧的 `br.conn` 持有的连接被直接覆盖，从未关闭**。如果有 N 个 DataNode 依次失败，泄漏 N-1 个连接。
- **修复**: 在覆盖 `br.conn` 之前，先检查并关闭旧连接。

---

### CRIT-5: BlockReader.connectNext() 多路径连接泄漏

- **文件**: `internal/transfer/block_reader.go:161-232`
- **行号**: 174-176，178-183，226-229
- **描述**: `connectNext()` 方法中至少 3 条错误路径在返回 error 前没有关闭已建立的 `conn`：
  1. `writeBlockReadRequest(conn)` 失败（line 174-176）
  2. `readBlockOpResponse(conn)` 失败或 status 非 SUCCESS（line 178-183）
  3. `conn.SetDeadline()` 失败（line 226-229）
- **修复**: 为每个错误路径添加 `conn.Close()`。

---

### CRIT-6: readPrefixedMessage 过度读取 — 协议流损坏

- **文件**: `internal/transfer/transfer.go:34-65`
- **行号**: 36-37、50-52
- **描述**: `io.ReadAtLeast(r, varintBytes, binary.MaxVarintLen32)` 总是从连接中精确读取 5 字节。如果 varint 编码的消息总长度（varint + payload）< 5 字节，多余的字节已经被消耗且无法归还。代码中的检测 `varintLength + int(respLength) < n` 返回 `errInvalidResponse`，但**多余字节已属于下一条消息，连接处于不同步状态**。
- **影响路径**:
  - 通过 bufio 读取时（`block_write_stream.go:265`）可缓解（bufio 缓冲多余字节）
  - 裸连接路径（`checksum_reader.go:129`、`transfer.go:97`）仍受影响
- **修复**: 先读取 varint 长度所需的字节数（1-5 字节），然后再读取 payload，而非固定读取 5 字节。

---

### CRIT-7: validateChecksum 无边界检查 → panic

- **文件**: `internal/transfer/block_read_stream.go:127-142`
- **行号**: 133
- **描述**: `checksumBytes := s.checksums.Bytes()[checksumOffset : checksumOffset+4]` — 如果恶意/损坏的 DataNode 发送的校验和数据字节数少于 `numChunks * 4`，**切片越界 panic**。攻击者可通过受损的 DataNode 使客户端崩溃。
- **修复**: 在校验和缓冲区索引前添加边界检查，或使用安全的子切片方法。

---

### CRIT-8: sasl_dialer.go Token 密码 nil 解引用 → panic

- **文件**: `internal/transfer/sasl_dialer.go:69-91`
- **行号**: 71
- **描述**: `ourToken.Password = d.Token.Password[:]` — 如果 `d.Token` 或 `d.Token.Password` 为 nil（协议异常时可能发生），触发 **nil 解引用 panic**，整个进程崩溃。
- **修复**: 添加 `d.Token != nil && d.Token.Password != nil` 检查。

---

### CRIT-9: NamenodeConnection 双重 Close() → panic

- **文件**: `internal/rpc/namenode.go:301-313`
- **行号**: 302
- **描述**: `close(c.done)` 没有保护防止重复关闭。两个 goroutine 同时或先后调用 `Close()`，第二次调用触发 **panic: close of closed channel**。
- **修复**: 使用 `sync.Once` 保护 channel 关闭，或使用原子标记 + `sync.Once`。

---

### CRIT-10: 所有网络拨号使用 context.Background() — 无法取消/超时

- **文件**:
  - `internal/rpc/namenode.go:155`
  - `internal/transfer/block_reader.go:168`
  - `internal/transfer/block_writer.go:129`
  - `internal/transfer/checksum_reader.go:74`
- **描述**: 所有内部 Dial 调用使用 `context.Background()`。如果 NameNode/DataNode 网络不可达，拨号会阻塞到 TCP 栈超时（通常 30-120 秒）。即使在连接后通过 `SetDeadline` 设置了 IO 超时，**连接建立阶段本身不可取消**。这还导致 `Close()` 可能永久阻塞（当 `renewLeases` goroutine 卡在 I/O 时）。
- **修复**: 添加可配置的拨号超时上下文，例如 `context.WithTimeout(parent, 10*time.Second)`。

---

### CRIT-11: block_write_stream 多路径数据竞争

- **文件**: `internal/transfer/block_write_stream.go`
- **行号**: 126、134、145、160、195
- **描述**:
  1. `Write()` 在锁外调用 `s.buf.Write(b)`（line 134），而 `flush()` 在锁内并发读 `s.buf`
  2. `s.closed` 在 `Write()`（line 126）和 `finish()`（line 145）之间无锁竞争
  3. `s.offset` 在锁内写入（line 195 的 `flush()`），但在 `finish()` 中无锁读取（line 160 的 `lastPacket` 构造）
- **修复**: 将 `s.buf.Write(b)` 移入锁保护范围；为 `s.closed` 和 `s.offset` 添加原子操作或锁保护。

---

### CRIT-12: io.ReadAtLeast 在空/小消息时死锁风险

- **文件**: `internal/transfer/transfer.go:36`
- **行号**: 36
- **描述**: `io.ReadAtLeast(r, varintBytes, binary.MaxVarintLen32)` 要求读取至少 5 字节。当 DataNode 发送的消息总字节数 < 5 时，此调用**永远阻塞**，等待永远不会到来的更多数据，导致连接死锁。
- **修复**: 改用 `io.ReadFull` 先读取 1 字节判断 varint 长度，或使用 `bufio.Reader` 包装后读取。

---

## 🔴 高危漏洞

### HIGH-1: 没有 TCP Read/Write Deadline — Close() 可能永远阻塞

- **文件**: `internal/rpc/namenode.go:130,282-297`
- **行号**: 130（启动 goroutine）、282-297（`renewLeases` 函数）
- **描述**: `c.conn` 上从未设置 `SetReadDeadline`/`SetWriteDeadline`。当 `renewLeases` goroutine 在执行 `Execute()` I/O 时 NameNode 挂死，goroutine 永远卡在 `readResponse`。此时主 goroutine 调用 `Close()` 等待 `reqLock` → **永久阻塞**。
- **修复**: 建立连接后设置合理的 I/O 超时（如 `SetDeadline(time.Now().Add(30*time.Second))`），或在连接上包装一层支持 context 取消的读写。

---

### HIGH-2: Close() 后 conn 未置 nil — 后续 Execute 使用已关闭连接

- **文件**: `internal/rpc/namenode.go:301-309`
- **行号**: 308-310
- **描述**: `Close()` 关闭 `c.conn` 但没有 `c.conn = nil`。如果 `renewLeases` goroutine 在 `Close()` 之后获得 `reqLock` 并调用 `Execute()`，`resolveConnection()` 看到 `c.conn != nil` 返回 nil（认为连接可用），然后向已关闭的连接写入数据，收到静默错误。
- **修复**: 在 `c.conn.Close()` 之后设置 `c.conn = nil`。

---

### HIGH-3: renewLeases goroutine 无 panic recover

- **文件**: `internal/rpc/namenode.go:130,282-297`
- **行号**: 130（启动）、282（函数开始）
- **描述**: `renewLeases` 以后台 goroutine 运行，没有 `defer recover()`。任何 panic（如 `c.conn` 为 nil 时的 nil pointer dereference）都会**crash 整个进程**。
- **修复**: 在 `renewLeases` 函数开头添加 `defer` 恢复。

---

### HIGH-4: ReadAt 违反 io.ReaderAt 契约

- **文件**: `file_reader.go:233-256`
- **行号**: 233、242
- **描述**: `ReadAt()` 调用 `f.Seek(off, 0)` 来修改 `f.offset`。Go 标准库的 `io.ReaderAt` 约定要求**不得修改文件偏移**。这破坏了与标准库的接口兼容性。
- **修复**: `ReadAt` 应自行定位到目标偏移量而不修改 `f.offset`，或使用独立的只读路径。

---

### HIGH-5: newClientID 使用 math/rand — ClientID 可预测

- **文件**: `internal/rpc/rpc.go:20-29`
- **行号**: 23-26
- **描述**: ClientID 使用 `math/rand` 生成，种子来自 `time.Now().UnixNano()`。这在密码学上不安全。ClientID 被用作 RPC 标头中的客户端标识。在**无 Kerberos** 的集群中，客户端身份主要通过 ClientName 识别，可预测的 ID 允许攻击者模拟客户端。
- **修复**: 使用 `crypto/rand.Read` 替换 `math/rand`。

---

### HIGH-6: BlockWriter 无 DataNode 故障转移

- **文件**: `internal/transfer/block_writer.go:63-65,77-78,83,112`
- **行号**: 多处 TODO 注释
- **描述**: 代码多处明确注释 "TODO: handle failures, set up recovery pipeline"。BlockWriter 一旦写入出错，管道进入**不可恢复的无效状态**，已确认的数据可能丢失。
- **修复**: 实现 DataNode 管道重建和故障转移逻辑（参考 Java HDFS 客户端实现）。

---

### HIGH-7: put.go 符号链接遍历 — 任意文件上传到 HDFS

- **文件**: `cmd/hdfs/put.go:96-129`
- **行号**: 96（`filepath.Walk`）、129（`os.Open(p)`）
- **描述**: `filepath.Walk` 遍历本地目录时使用 `os.Lstat` 获取文件信息。但 `else` 分支中 `os.Open(p)` **跟随符号链接**。如果上传目录包含指向 `/etc/passwd` 等敏感文件的符号链接，文件内容将被上传到 HDFS。
- **攻击场景**: 多用户系统上，低权限用户在共享目录中创建指向 `/etc/shadow` 的符号链接，诱使管理员执行 `gohdfs put /shared_dir /hdfs/dest`。
- **修复**: 检测符号链接（`fi.Mode()&os.ModeSymlink != 0`）时跳过或通过 `filepath.EvalSymlinks` 解析后检查是否在源目录范围内。

---

## 🟡 中危漏洞

### M-1: lease 续约错误被静默忽略

- **文件**: `internal/rpc/namenode.go:282-297`
- **行号**: 293
- **描述**: `c.Execute("renewLease", req, resp)` 的错误返回值被完全丢弃（注释：`// Ignore any errors.`）。如果 lease 续约持续失败，HDFS 服务端会过期客户端 leases，导致**后续写入收到 `LeaseExpiredException`**，数据写入失败。
- **修复**: 至少记录日志，或在连续失败 N 次后关闭连接并通知上层。

---

### M-2: Execute 对 StandbyException 无限重试

- **文件**: `internal/rpc/namenode.go:188-222`
- **行号**: 195-219
- **描述**: 当 NameNode 返回 `StandbyException` 时，客户端无限重试。虽然 `resolveConnection` 有 5 秒后退，但**没有整体超时或最大重试次数**。NameNode 持续处于 Standby 状态时，客户端会无止境重试。
- **修复**: 添加带最大重试次数的上下文感知重试。

---

### M-3: rand.Seed() 重复调用

- **文件**: `internal/rpc/rpc.go:23`
- **行号**: 23
- **描述**: `rand.Seed(time.Now().UTC().UnixNano())` 在每次 `newClientID()` 调用时执行。Go 1.20+ 中 `math/rand` 自动以加密随机数初始化，手动 `Seed()` 反而降低熵值。Go 1.20 前 `math/rand` 全局锁不足，并发调用有数据竞争。
- **修复**: 移除 `rand.Seed()`，仅用 `rand.Intn`（1.20+）或在 `init()` 中播种。

---

### M-4: datanodeFailures 全局 map 无大小限制

- **文件**: `internal/transfer/datanode_failover.go:8-10`
- **行号**: 8-10
- **描述**: `datanodeFailures` 是一个全局 map，所有 `BlockReader` 和 `ChecksumReader` 实例共享。条目永不过期、永不删除。在大规模集群中（数千个 DataNode），此 map 会无限增长。
- **修复**: 添加 TTL 过期机制或固定大小的 LRU 缓存。

---

### M-5: Close() 后 renewLeases goroutine 可能继续运行

- **文件**: `internal/rpc/namenode.go:130,282-297`
- **行号**: 130
- **描述**: 如果 `renewLeases` 在 `Close()` 释放锁之后触发 ticker，它会建立新的连接并继续执行续约。虽然最终会收到 `c.done` 信号，但造成了一次多余的连接建立和 RPC 调用。
- **修复**: 在 `Close()` 退出前确保 `renewLeases` 已停止（添加一个 `sync.WaitGroup` 等待 goroutine 退出）。

---

### M-6: SASL challenge 正则不支持转义字符和空格

- **文件**: `internal/sasl/challenge.go:47`
- **行号**: 47
- **描述**: RFC 2831 允许在带引号的字符串中使用 quoted-pair 转义（`\"`、`\\`），以及 key-value 对之间的空格。当前正则 `,?([a-zA-Z0-9]+)=(\"([^\"]+)\"|([^,]+)),?` 不支持这些情况。
- **修复**: 实现状态机解析器，或扩展正则以符合 RFC 2831。

---

### M-7: readPacketHeader 中 packetHeaderLength 无上限检查

- **文件**: `internal/transfer/block_read_stream.go:169-188`
- **行号**: 178
- **描述**: `packetHeaderLength` 来自网络数据（uint16），没有上限检查。恶意 DataNode 可以发送 65535 的报头长度，触发 `make([]byte, packetHeaderLength)` 分配 64KB 内存。虽然不至 OOM，但可作为 DoS 向量。
- **修复**: 添加合理的最大报头长度检查。

---

### M-8: get.go 不可靠的路径前缀剥离

- **文件**: `cmd/hdfs/get.go:42`
- **行号**: 42
- **描述**: `strings.TrimPrefix(p, source)` 用于从 Walk 返回的路径中剥离源路径前缀。当 `source = "/a/b"` 而路径 `p = "/a/bbb/file.txt"` 时（虽然 Walk 不应返回此路径），`TrimPrefix` 会给出错误结果。代码设计脆弱，依赖 Walk 的行为保证。
- **修复**: 使用 `strings.TrimPrefix(p+"/", source+"/")` 确保目录边界完整匹配。

---

### M-9: CopyToLocal 目标路径符号链接覆盖

- **文件**: `client.go:267`
- **行号**: 267
- **描述**: `os.Create(dst)` 跟随符号链接。如果目标路径 `fullDest` 是一个已存在的符号链接，文件的写入会覆盖链接目标。在多用户环境共享目录中（如 `/tmp`），攻击者可预先创建符号链接指向受害者文件。
- **修复**: 在 `os.Create` 之前使用 `os.Lstat` 检查目标是否为符号链接，若是则拒绝操作。

---

### M-10: Read/Seek 使用 Open 时捕获的过时文件大小

- **文件**: `file_reader.go:138-174`
- **行号**: 150、155
- **描述**: `Seek(offset, io.SeekEnd)` 使用 `f.info.Size()`（Open 时捕获）。如果文件被截断或追加，`SeekEnd` 计算错误位置，`off > f.info.Size()` 边界检查可能拒绝有效偏移。
- **修复**: Seek to end 时重新从 NameNode 获取文件大小，或记录此限制。

---

### M-11: block_writer_test.go 测试覆盖严重不足

- **文件**: `internal/transfer/block_writer_test.go`
- **行号**: 全文件
- **描述**: 仅有 3 个测试，全部测试 `makePacket()` 的打包大小计算。**没有测试**: ack 处理、错误恢复、心跳机制、连接生命周期、并发安全、`finish()` 流程。对该文件的复杂并发行为而言覆盖率严重不足。

---

## 🟢 低危/信息项

| # | 文件 | 描述 |
|---|------|------|
| L-1 | `client.go:7` | 使用已废弃的 `io/ioutil` 包 |
| L-2 | `internal/transfer/block_reader.go:9` | 使用已废弃的 `io/ioutil` 包 |
| L-3 | `hadoopconf/hadoopconf.go:8` | 使用已废弃的 `io/ioutil` 包 |
| L-4 | `internal/rpc/error.go:43` | `DatanodeError` 为空结构体，可能是不完整实现或已废弃残余 |
| L-5 | `internal/sasl/sasl.go:1` | 仅包含包声明，无实际代码 |
| L-6 | `internal/transfer/digest_md5.go` | 协议要求使用 MD5/RC4，密码学上已废弃但非实现缺陷（RFC 2831 兼容） |
| L-7 | `cmd/hdfs/chown.go:14-26` | 空 owner/group 字符串可能发送非法 RPC 参数 |
| L-8 | `cmd/hdfs/main.go:232` | `HADOOP_USER_NAME` 环境变量直接作为 HDFS 用户身份，无输入验证 |
| L-9 | `hadoopconf/hadoopconf.go:19,84-90` | 配置文件中可能包含明文密码，HadoopConf map 在内存中保留 |
| L-10 | `cmd/hdfs/df.go:28,35` | `HADOOP_NAMENODE` 环境变量值直接显示在命令行输出中 |
| L-11 | `internal/rpc/namenode.go:39` | `currentRequestID` 为 int32，约 21 亿次 RPC 后溢出（68 年场景） |
| L-12 | 全局 | **49 个 `go vet` 警告** — 全部为 `os.PathError` 未使用键名字段 |
| L-13 | `go.mod` | Go 1.19.2（发布于 2022 年 9 月，已过时） |
| L-14 | `go.mod` | `golang.org/x/net v0.21.0` 有已知 CVE（建议升级到 v0.36.0+） |
| L-15 | `.github/` | 缺少 SECURITY.md、PR 模板、安全策略 |

---

## 各模块统计

| 模块 | 🔴 严重 | 🔴 高 | 🟡 中 | 🟢 低 | 合计 |
|------|---------|-------|-------|-------|------|
| `internal/rpc/` | 2 | 4 | 3 | 1 | **10** |
| `internal/transfer/` | 8 | 2 | 3 | 3 | **16** |
| 核心 API（`client.go`, `file_*.go`, 等） | 2 | 1 | 1 | 0 | **4** |
| `internal/sasl/` | 0 | 0 | 1 | 1 | **2** |
| `cmd/hdfs/` | 0 | 1 | 2 | 3 | **6** |
| `hadoopconf/` | 0 | 0 | 0 | 2 | **2** |
| **全局（跨模块）** | 0 | 0 | 1 | 5 | **6** |
| **总计** | **12** | **7** | **11** | **15** | **45+** |

---

## 修复优先级建议

### 🚨 立即修复（触发 panic / 数据损坏 / 连接泄漏）

```
1. CRIT-1 + CRIT-2:  为 FileReader/FileWriter/Client 添加互斥锁保护
                      → file_reader.go, file_writer.go, client.go, defaults.go

2. CRIT-9:           sync.Once 保护 close(c.done) 防止双重 Close panic
                      → internal/rpc/namenode.go

3. CRIT-7:           validateChecksum 添加边界检查
                      → internal/transfer/block_read_stream.go

4. CRIT-8:           Token.Password nil 检查
                      → internal/transfer/sasl_dialer.go

5. CRIT-3 + CRIT-4 + CRIT-5:
                     连接泄漏全面修复（ChecksumReader + BlockReader 4 处）
                     → internal/transfer/checksum_reader.go
                     → internal/transfer/block_reader.go
```

### ⚠️ 尽快修复（连接 hang / 协议流损坏 / 安全风险）

```
6. CRIT-10 + HIGH-1: 为所有拨号添加上下文超时
                      → internal/rpc/namenode.go
                      → internal/transfer/block_reader.go
                      → internal/transfer/block_writer.go
                      → internal/transfer/checksum_reader.go

7. HIGH-2:           Close() 中设置 c.conn = nil
                      → internal/rpc/namenode.go

8. CRIT-6:           readPrefixedMessage 改为按 varint 长度读取
                      → internal/transfer/transfer.go

9. HIGH-5:           newClientID 改用 crypto/rand
                      → internal/rpc/rpc.go

10. HIGH-3:          renewLeases 添加 defer recover
                      → internal/rpc/namenode.go
```

### 🔵 规划修复（功能完整性与健壮性）

```
11. HIGH-6:          BlockWriter DataNode 故障转移实现
                      → internal/transfer/block_writer.go

12. HIGH-7:          put.go 符号链接检查/跳过
                      → cmd/hdfs/put.go

13. M-1:             lease 续约失败告警
                      → internal/rpc/namenode.go

14. M-2:             StandbyException 添加最大重试次数
                      → internal/rpc/namenode.go

15. M-4:             datanodeFailures 添加 TTL 过期清理
                      → internal/transfer/datanode_failover.go

16. CRIT-11:         block_write_stream 数据竞争修复
                      → internal/transfer/block_write_stream.go

17. L-14:            升级依赖修复已知 CVE
                      → go.mod（升级 x/net, x/crypto）
```

---

## 附注

### 未发现问题

- **命令注入**: 无 `os/exec` 使用 — ✅ 安全
- **XML XXE**: Go 的 `encoding/xml` 不处理 DTD 实体 — ✅ 安全
- **硬编码凭据**: 无可疑硬编码密码/密钥 — ✅ 安全
- **SQL 注入**: 不涉及数据库 — ✅ 安全
- **竞态检测通过**: `go test -race ./internal/... ./hadoopconf/...` 全部通过 (21 passed) — ⚠️ 注意：因为测试全部是单元测试，没有并发场景，所以竞态检测未能覆盖生产中的并发问题

### 已知限制

- 项目从 `colinmarc/hdfs` fork，最后一次大版本更新约在 2022 年
- CI 中无竞态检测（`-race`）、无静态分析（`staticcheck`、`gosec`）、无 `govulncheck`
- Go 版本 1.19.2 过低，不支持 `io` 包新特性
- 所有集成测试需要真实 HDFS 集群，无法在 CI 中自动运行

---

*报告由 Sisyphus 自动生成，基于全量代码审查、go vet 静态分析和 git 历史审计。*
