# common_old：旧实现归档

本目录由原 `common` 整体迁入，保留历史源码、测试、文档以及重构前的实验性实现，仅供重构参考与迁移对照，不代表新版稳定 API。

归档时仅调整了内部导入路径及相关文档路径，没有重写组件逻辑。此目录仍属于根 Go module，会被 `go test ./...` 和 `go vet ./...` 扫描；它不是独立模块，也不提供原 `common/...` 导入路径的兼容层。

各目录对应一个 Go 包，历史说明见包内 README。环境要求以根目录 [go.mod](<../go.mod>) 为准，旧文档中的设计与使用限制仍需在重构时重新核验。

| 目录 | 主要能力 |
| --- | --- |
| [consul](<consul>) | 早期 Consul 接口与未完成实现 |
| [consul_new](<consul_new/README.md>) | Consul 客户端、服务发现及配置监听 |
| [core](<core>) | 组件与容器实验实现 |
| [file_utils](<file_utils>) | 文件压缩工具 |
| [container](container/README.md) | Queue、Set、SortedMap、LRU、分片 LRU、2Q 缓存 |
| [encode_utils](encode_utils/README.md) | UTF-8、GBK、GB18030、HZ-GB2312 编解码 |
| [http_utils](http_utils/README.md) | HTTP Session、请求参数、文件上传、Hook、响应解析 |
| [logger](logger/README.md) | 文件日志写入、按大小轮转、备份清理和 gzip 压缩 |
| [mongo_driver](mongo_driver/README.md) | MongoDB 节点管理、泛型集合、查询与更新构建器 |
| [network](network/README.md) | TCP/KCP/WebSocket、Server/Client、依赖工厂、心跳和流量统计 |
| [options](options/README.md) | 泛型函数式选项接口 |
| [pool](pool/README.md) | 泛型对象池和可复用 Buffer |
| [pool/gpool](pool/gpool/README.md) | 固定工作者池和并发任务执行器 |
| [profile](profile/README.md) | pprof、强制 GC 和堆快照接口 |
| [timer](timer/README.md) | 单次与周期定时任务 |

导入路径统一以 `github.com/peng-qing/go_tools/common_old/` 开头。
