package xpool

// Option 配置Pool 的可选行为
type Option[T any] func(pool *Pool[T])

// WithName 指定对象池名称
func WithName[T any](name string) Option[T] {
	return func(pool *Pool[T]) {
		pool.name = name
	}
}

// WithObserver 注入PoolObserver
func WithObserver[T any](obs PoolObserver) Option[T] {
	return func(pool *Pool[T]) {
		pool.observer = obs
	}
}
