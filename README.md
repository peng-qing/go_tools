# go_tools

面向 Go 服务端开发的工具库，正在按职责逐步重构。新版组件从小而明确的 API 开始，优先兼容标准库，不要求业务接入统一的框架或错误分类体系。

当前新版组件为 [xerror](<xerror/>)，提供 panic 诊断和普通错误的可选调用栈。旧实现位于 [common_old](<common_old/README.md>)，仅作为迁移参考，不建议新业务依赖。新版 API 尚处于演进阶段，使用时请固定版本或提交。

## 环境与安装

模块路径为 `github.com/peng-qing/go_tools`，Go 版本要求以 [go.mod](<go.mod>) 为准，当前声明为 **Go 1.27.3**。

```bash
go get github.com/peng-qing/go_tools/xerror
```

[xerror](<xerror/>) 自身只使用 Go 标准库；根模块仍保留归档组件所需的第三方依赖。

## xerror：错误诊断

### 设计边界

| 场景 | 推荐方式 |
| --- | --- |
| 定义预期错误 | `errors.New` |
| 为返回错误补充上下文 | `fmt.Errorf("operation: %w", err)` |
| 判断具体错误或提取详情 | `errors.Is` / `errors.As` |
| 聚合错误 | `errors.Join` |
| 为普通返回错误捕获调用栈 | `xerror.WithStack` / `xerror.WithStackSkip` |
| 保存恢复后的 panic 原始值及现场 | `xerror.NewPanicError` |

不自动 recover，不自动打印日志，不决定重试策略，也不把同类错误视为同一个 sentinel。

### 为普通错误附加堆栈

```go
package main

import (
    "errors"
    "fmt"
    "os"

    "github.com/peng-qing/go_tools/xerror"
)

func readConfig(path string) ([]byte, error) {
    data, err := os.ReadFile(path)
    if err != nil {
        return nil, xerror.WithStack(
            fmt.Errorf("read config %q: %w", path, err),
        )
    }
    return data, nil
}

func main() {
    _, err := readConfig("config.json")
    if err == nil {
        return
    }
    if errors.Is(err, os.ErrNotExist) {
        fmt.Println("configuration does not exist")
    }
    fmt.Printf("%v\n", err)  // 错误消息
    fmt.Printf("%+v\n", err) // 错误消息及堆栈
}
```

`WithStack(nil)` 和 `WithStackSkip(nil, skip)` 都返回 nil。普通输出保持原错误的消息，`Unwrap` 保留原错误，因此标准库查询不会失效。

在辅助函数中可以额外跳过一帧：

```go
func annotate(err error) error {
    if err == nil {
        return nil
    }
    return xerror.WithStackSkip(fmt.Errorf("load config: %w", err), 1)
}
```

跳帧规则：

- `skip=0`：与 `WithStack` 相同，从调用者开始。
- `skip=1`：额外跳过调用它的辅助函数。
- 负数，以及加上内部偏移量会溢出的极大值：按 0 处理。
- 超出实际调用栈深度：堆栈为空，但原错误仍被保留。

当前最多捕获 32 个 PC，并使用 `runtime.CallersFrames` 展开。每次调用都新建包装并捕获当前位置，不自动去重；不要在每层返回时机械地重复调用。

### 在隔离边界恢复 panic

```go
func runTask(task func()) (err error) {
    defer func() {
        if value := recover(); value != nil {
            err = xerror.NewPanicError("worker.Run", value)
        }
    }()

    task()
    return nil
}
```

`NewPanicError` 必须在恢复 panic 的 deferred 函数执行期间调用，才能保留实际 panic 的调用路径。它自身不调用 `recover()`；构造函数也允许直接传入 nil，但这不代表实际发生过 panic。

`PanicError` 提供：

- `Action()`：操作名称。
- `Value()`：原始 panic 值，不转换成字符串、不深拷贝。
- `Stack()`：通过 `debug.Stack()` 捕获的当前 goroutine 堆栈副本，调用者修改副本不会影响内部数据。
- `StackTrace()`：捕获的堆栈文本。
- `Unwrap()`：当原始值实现 `error` 时返回该值，否则返回 nil。

可以在外层包装或 `errors.Join` 后查询：

```go
var pe *xerror.PanicError
if errors.As(err, &pe) {
    fmt.Printf("action: %s\n", pe.Action())
    fmt.Printf("panic value: %v\n", pe.Value())
    fmt.Printf("%+v\n", pe)
}
```

默认的现代 Go 运行时会把 `panic(nil)` 转换为 `*runtime.PanicNilError`；不要启用历史兼容选项 `GODEBUG=panicnil=1` 后仍假设 `recover() != nil` 能识别这类 panic。

### 格式化与日志注意事项

两类错误均支持以下格式：

| 格式 | 行为 |
| --- | --- |
| `%v` / `%s` | 简洁错误消息 |
| `%q` | 带双引号的错误消息 |
| `%+v` | 诊断输出，包含捕获的堆栈 |

普通格式保留宽度、精度等格式参数；`%+v` 诊断模式不对完整堆栈做宽度或精度裁剪。

**错误查询可以穿过包装，但详细格式化不保证穿过所有包装。** `WithStack` 会向直接底层错误传播 `%+v`；标准库 `fmt.Errorf("...: %w", err)` 和 `errors.Join` 不会自动递归输出内层的 `%+v` 堆栈。因此，普通错误通常在补充消息后再调用 `WithStack`；对于 panic，可用 `errors.As` 提取后显式记录：

```go
var pe *xerror.PanicError
if errors.As(err, &pe) {
    logger.Error("component panicked",
        slog.Any("err", err),
        slog.String("action", pe.Action()),
        slog.String("stack", pe.StackTrace()),
    )
}
```

上述日志片段使用 `log/slog`。默认 `slog.Any("err", err)` 不会自动按 `%+v` 打印堆栈。`errors.As` 只返回错误树中的第一个匹配值；聚合结果可能有多个 panic，应在各恢复边界分别记录，或显式遍历错误树。

不要仅因为 `PanicError` 的底层错误是 EOF 或超时就忽略异常；是否继续运行由上层策略决定。原始 `Value()` 可能引用可变对象，并发访问仍需调用方自行保证安全。

## 仓库结构

```text
go_tools/
├── xerror/       # 新版错误诊断组件及测试
├── common_old/   # 旧组件、测试与历史文档
├── docs/         # 文档资料
├── go.mod        # 模块声明及依赖
├── go.sum        # 依赖校验信息
├── LICENSE       # MIT 许可证
└── README.md
```

旧组件包括容器、网络、Consul、日志、对象池、定时器及 MongoDB 等，参见 [归档说明](<common_old/README.md>)。原 `common/<package>` 导入路径不再保留兼容转发包；归档路径也不是新版 API 的承诺。新实现不依赖归档代码作为长期基础。

## 测试与检查

在仓库根目录执行。以下命令限制构建和测试并发，适合资源较少的开发环境：

```bash
# 新版组件单元测试与覆盖率
GOMAXPROCS=2 go test -p 1 -parallel 1 ./xerror -count=1 -cover

# 静态检查
GOMAXPROCS=2 go vet -p 1 ./xerror

# 竞态检查（需要平台支持和可用的 C 编译器）
GOMAXPROCS=2 go test -race -p 1 -parallel 1 ./xerror -count=1

# 编译根模块全部包及其测试，不执行用例
GOMAXPROCS=2 go test -p 1 -parallel 1 ./... -run '^$'

# 单独执行归档测试：可能需要网络、外部服务或其他环境条件
GOMAXPROCS=2 go test -p 1 -parallel 1 ./common_old/... -count=1 -timeout=120s
```

测试覆盖原始 panic 值、底层错误查询、包装与聚合、堆栈副本、格式化、调用起点、额外跳帧及边界值。避免断言固定的堆栈文本、绝对路径或机器相关性能数字。

[common_old](<common_old/README.md>) 仍属于根模块，`go test ./...` 会包含归档用例；编译检查通过不等于完整归档测试通过。

## 重构约定

1. 按职责迁移，不直接复制整个旧包；先明确边界和必要性。
2. 优先兼容标准库，额外能力按需加入，不预建万能框架。
3. 新增组件同步补充测试和使用说明；涉及并发时明确生命周期。
4. 依赖清理与组件迁移分开进行，不无关升级依赖。
5. 归档内容保留供对照，删除或隔离时另行确认。

## License

本项目基于 [MIT License](<LICENSE>) 开源。
