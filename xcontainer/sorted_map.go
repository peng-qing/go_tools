package xcontainer

import (
	"cmp"
	"iter"
)

// CompareFunc 定义 Key 的排序规则:
//   - < 0: a 排在 b 前面
//   - = 0: a 和 b 排序等价，但不一定是同一个 Key
//   - > 0: a 排在 b 后面
//
// Key 是否相同由 Go 的 == 决定。
//
// 比较规则必须稳定, 满足一致性与传递性
// 比较函数不得在比较过程中修改容器
type CompareFunc[K comparable] func(a, b K) int

// MapElement 表示一组键值对
type MapElement[K comparable, V any] struct {
	Key   K
	Value V
}

// sortedMapNode 内部双向链表节点 私有结构
type sortedMapNode[K comparable, V any] struct {
	key   K
	value V
	prev  *sortedMapNode[K, V]
	next  *sortedMapNode[K, V]
}

// SortedMap 使用 map 提供快速查询，使用双向链表维护有序遍历
//
// 必须通过 NewSortedMap 创建,初始化后不得按值复制
// 不支持并发读写, 调用方需要自行同步
//
// Key 必须满足原生 map 的要求, 且满足 key == key
// 不支持 NaN 或包含 NaN 导致自身不相等的 Key
type SortedMap[K comparable, V any] struct {
	nodes   map[K]*sortedMapNode[K, V]
	ptrHead *sortedMapNode[K, V]
	ptrTail *sortedMapNode[K, V]
	compare CompareFunc[K]
}

// NewSortedMap 创建有序Map容器 - 自定义类型Key值
func NewSortedMap[K comparable, V any](compare CompareFunc[K]) *SortedMap[K, V] {
	if compare == nil {
		panic("container: SortedMap requires a non-nil compare function")
	}
	return &SortedMap[K, V]{
		nodes:   make(map[K]*sortedMapNode[K, V]),
		compare: compare,
	}
}

// NewOrderedMap 使用默认升序创建有序 Map
// 支持原始数据类型为底层类型的默认处理
func NewOrderedMap[K cmp.Ordered, V any]() *SortedMap[K, V] {
	return NewSortedMap[K, V](cmp.Compare[K])
}

// Size 返回元素个数
func (s *SortedMap[K, V]) Size() int {
	return len(s.nodes)
}

// Empty 判断容器是否为空
func (s *SortedMap[K, V]) Empty() bool {
	return len(s.nodes) == 0
}

// Clear 清空元素 保留比较函数
func (s *SortedMap[K, V]) Clear() {
	s.nodes = make(map[K]*sortedMapNode[K, V])
	s.ptrHead = nil
	s.ptrTail = nil
}

// Exists 判断 Key 是否存在
func (s *SortedMap[K, V]) Exists(key K) bool {
	_, exists := s.nodes[key]
	return exists
}

// Get 获取 Value, Key不存在是返回 V 的零值 和 false
func (s *SortedMap[K, V]) Get(key K) (V, bool) {
	if node, exists := s.nodes[key]; exists {
		return node.value, true
	}

	var zero V
	return zero, false
}

// Insert 插入或更新元素 返回是否插入新Key
func (s *SortedMap[K, V]) Insert(key K, value V) bool {
	if key != key {
		panic("container: SortedMap key must equal itself")
	}
	if node, exists := s.nodes[key]; exists {
		node.value = value
		return false
	}

	// 先完成所有比较再修改 map 和链表
	// 如果比较函数Panic 此次插入无效 不会发生修改
	var ptrBefore *sortedMapNode[K, V]
	switch {
	case s.ptrHead == nil:
		// 空链表 --- 直接追加
	case s.compare(s.ptrTail.key, key) <= 0:
		// 新key 不小于尾节点 --- 直接追加
		// 这么处理同步保证了排序等价的Key按插入顺序排序
	case s.compare(s.ptrHead.key, key) > 0:
		// 新Key小于头节点 --- 插入头部
		ptrBefore = s.ptrHead
	default:
		ptrBefore = s.ptrHead.next
		for ptrBefore != nil && s.compare(ptrBefore.key, key) <= 0 {
			ptrBefore = ptrBefore.next
		}
	}
	node := &sortedMapNode[K, V]{
		key:   key,
		value: value,
	}

	s.nodes[key] = node
	s.linkBefore(node, ptrBefore)

	return true
}

// linkBefore 将 ptrNode 插入到 ptrBefore 前面, ptrBefore 为nil时插入到尾部
func (s *SortedMap[K, V]) linkBefore(ptrNode, ptrBefore *sortedMapNode[K, V]) {
	if ptrBefore == nil {
		ptrNode.prev = s.ptrTail
		if s.ptrTail == nil {
			s.ptrHead = ptrNode
		} else {
			s.ptrTail.next = ptrNode
		}
		s.ptrTail = ptrNode
		return
	}

	ptrNode.prev = ptrBefore.prev
	ptrNode.next = ptrBefore

	if ptrBefore.prev == nil {
		s.ptrHead = ptrNode
	} else {
		ptrBefore.prev.next = ptrNode
	}

	ptrBefore.prev = ptrNode
}

// Delete 删除 Key, true 表示成功删除 false 表示key不存在
func (s *SortedMap[K, V]) Delete(key K) bool {
	ptrNode, exists := s.nodes[key]
	if !exists {
		return false
	}
	// 删除 map
	delete(s.nodes, key)

	// 删除链表
	if ptrNode.prev == nil {
		s.ptrHead = ptrNode.next
	} else {
		ptrNode.prev.next = ptrNode.next
	}

	if ptrNode.next == nil {
		s.ptrTail = ptrNode.prev
	} else {
		ptrNode.next.prev = ptrNode.prev
	}

	ptrNode.prev = nil
	ptrNode.next = nil

	return true
}

// First 返回排序后的第一个键值对
func (s *SortedMap[K, V]) First() (*MapElement[K, V], bool) {
	if s.ptrHead == nil {
		return nil, false
	}
	return &MapElement[K, V]{
		Key:   s.ptrHead.key,
		Value: s.ptrHead.value,
	}, true
}

// Last 返回排序后的最后一个键值对
func (s *SortedMap[K, V]) Last() (*MapElement[K, V], bool) {
	if s.ptrTail == nil {
		return nil, false
	}
	return &MapElement[K, V]{
		Key:   s.ptrTail.key,
		Value: s.ptrTail.value,
	}, true
}

// Range 按顺序遍历
//
// yield 返回 false 时停止, yield为 nil 时不执行
// 回调期间不得调用该容器的修改接口
func (s *SortedMap[K, V]) Range(yield func(key K, value V) bool) {
	if yield == nil {
		return
	}
	for ptrCursor := s.ptrHead; ptrCursor != nil; ptrCursor = ptrCursor.next {
		if !yield(ptrCursor.key, ptrCursor.value) {
			return
		}
	}
}

// RangeReverse 按逆序遍历 使用限制与 Range 相同
func (s *SortedMap[K, V]) RangeReverse(yield func(key K, value V) bool) {
	if yield == nil {
		return
	}
	for ptrCursor := s.ptrTail; ptrCursor != nil; ptrCursor = ptrCursor.prev {
		if !yield(ptrCursor.key, ptrCursor.value) {
			return
		}
	}
}

// Keys 返回按顺序排列的 Key 浅拷贝
func (s *SortedMap[K, V]) Keys() []K {
	keys := make([]K, 0, len(s.nodes))
	for ptrCursor := s.ptrHead; ptrCursor != nil; ptrCursor = ptrCursor.next {
		keys = append(keys, ptrCursor.key)
	}
	return keys
}

// Values 返回按 Key 顺序排列的 Value 浅拷贝
func (s *SortedMap[K, V]) Values() []V {
	values := make([]V, 0, len(s.nodes))
	for ptrCursor := s.ptrHead; ptrCursor != nil; ptrCursor = ptrCursor.next {
		values = append(values, ptrCursor.value)
	}
	return values
}

// MapElements 返回按顺序排列的键值对浅拷贝快照
func (s *SortedMap[K, V]) Entries() []*MapElement[K, V] {
	entries := make([]*MapElement[K, V], 0, len(s.nodes))
	for ptrCursor := s.ptrHead; ptrCursor != nil; ptrCursor = ptrCursor.next {
		entries = append(entries, &MapElement[K, V]{
			Key:   ptrCursor.key,
			Value: ptrCursor.value,
		})
	}
	return entries
}

// MapElements 返回独立的 map 浅拷贝
// 返回的 map 不保证遍历顺序, 修改其条目不会修改容器
func (s *SortedMap[K, V]) MapElements() map[K]V {
	result := make(map[K]V, len(s.nodes))
	for key, node := range s.nodes {
		result[key] = node.value
	}
	return result
}

// Iter 返回正向遍历序列迭代器
func (s *SortedMap[K, V]) Iter() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		s.Range(yield)
	}
}

// Backward 返回反向遍历序列迭代器
func (s *SortedMap[K, V]) BackwardIter() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		s.RangeReverse(yield)
	}
}
