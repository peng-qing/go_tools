package xcontainer

import (
	"iter"
	"sync"
	"unsafe"
)

// Set 集合
type SyncSet[T comparable] struct {
	data map[T]struct{} // 数据
	lock sync.RWMutex
}

// NewSet 创建集合
func NewSyncSet[T comparable]() *SyncSet[T] {
	return &SyncSet[T]{
		data: make(map[T]struct{}),
	}
}

// Empty 判断集合是否为空
func (s *SyncSet[T]) Empty() bool {
	s.lock.RLock()
	defer s.lock.RUnlock()

	return len(s.data) <= 0
}

// Count 获取集合元素数量
func (s *SyncSet[T]) Count() int {
	s.lock.RLock()
	defer s.lock.RUnlock()

	return len(s.data)
}

// Clear 清空集合
func (s *SyncSet[T]) Clear() {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.data = make(map[T]struct{})
}

// Push 添加值到集合中
func (s *SyncSet[T]) Push(val T) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.data[val] = struct{}{}
}

// Add 添加值到集合中
func (s *SyncSet[T]) Add(values ...T) {
	s.lock.Lock()
	defer s.lock.Unlock()

	for _, value := range values {
		s.data[value] = struct{}{}
	}
}

// Remove 从集合中移除某个值
func (s *SyncSet[T]) Remove(val T) {
	s.lock.Lock()
	defer s.lock.Unlock()

	delete(s.data, val)
}

// Remove 从集合中移除某个值
func (s *SyncSet[T]) Delete(vals ...T) {
	s.lock.Lock()
	defer s.lock.Unlock()

	for _, val := range vals {
		delete(s.data, val)
	}
}

// Value 获取集合的值
func (s *SyncSet[T]) Values() []T {
	s.lock.RLock()
	defer s.lock.RUnlock()

	values := make([]T, 0, len(s.data))
	for k := range s.data {
		values = append(values, k)
	}
	return values
}

// Contains 判断集合是否包含某个值
func (s *SyncSet[T]) Contains(val T) bool {
	s.lock.RLock()
	defer s.lock.RUnlock()

	_, ok := s.data[val]
	return ok
}

// Iter 集合迭代器
func (s *SyncSet[T]) Iter() iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, k := range s.Values() {
			if !yield(k) {
				return
			}
		}
	}
}

// ForEach 遍历 fn返回false停止遍历
func (s *SyncSet[T]) ForEach(fn func(T) bool) {
	for _, val := range s.Values() {
		if !fn(val) {
			return
		}
	}
}

// Range 遍历
func (s *SyncSet[T]) Range(fn func(T)) {
	for _, val := range s.Values() {
		fn(val)
	}
}

// Merge 并集
func (s *SyncSet[T]) Merge(s1 *SyncSet[T]) {
	if s1 == nil || s == s1 {
		return
	}

	// 按照地址锁序 避免 AB-BA 死锁
	first, second := s, s1
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(s1)) {
		first, second = s1, s
	}
	first.lock.Lock()
	defer first.lock.Unlock()
	second.lock.Lock()
	defer second.lock.Unlock()

	for k := range s1.data {
		s.data[k] = struct{}{}
	}
}

// Subtract 去除目标集合元素
func (s *SyncSet[T]) Subtract(other *SyncSet[T]) {
	if other == nil {
		return
	}
	if other == s {
		s.Clear()
		return
	}
	first, second := s, other
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(other)) {
		first, second = other, s
	}
	first.lock.Lock()
	defer first.lock.Unlock()
	second.lock.Lock()
	defer second.lock.Unlock()

	for k := range other.data {
		delete(s.data, k)
	}
}

// Union 并集
func (s *SyncSet[T]) Union(other *SyncSet[T]) *SyncSet[T] {
	first, second := s, other
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(other)) {
		first, second = other, s
	}
	first.lock.RLock()
	defer first.lock.RUnlock()
	if second != first {
		second.lock.RLock()
		defer second.lock.RUnlock()
	}

	merged := make(map[T]struct{}, len(s.data)+len(other.data))
	for k := range s.data {
		merged[k] = struct{}{}
	}
	for k := range other.data {
		merged[k] = struct{}{}
	}

	return &SyncSet[T]{
		data: merged,
	}
}

// Intersect 交集
func (s *SyncSet[T]) Intersect(other *SyncSet[T]) *SyncSet[T] {
	first, second := s, other
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(other)) {
		first, second = other, s
	}
	first.lock.RLock()
	defer first.lock.RUnlock()
	if first != second {
		second.lock.RLock()
		defer second.lock.RUnlock()
	}
	// 遍历更小的集合, 找更大的集合
	lenA, lenB := len(s.data), len(other.data)
	smaller, larger := s, other
	if lenA > lenB {
		smaller, larger = other, s
	}

	// 预分配: 最多 smaller 元素个数
	res := make(map[T]struct{}, len(smaller.data))
	for k := range smaller.data {
		if _, ok := larger.data[k]; ok {
			res[k] = struct{}{}
		}
	}

	return &SyncSet[T]{
		data: res,
	}
}

// Difference 差集 在s总不在other中的元素集合
func (s *SyncSet[T]) Difference(other *SyncSet[T]) *SyncSet[T] {
	first, second := s, other
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(other)) {
		first, second = other, s
	}
	first.lock.RLock()
	defer first.lock.RUnlock()
	if first != second {
		second.lock.RLock()
		defer second.lock.RUnlock()
	}

	res := make(map[T]struct{}, len(s.data))
	for k := range s.data {
		if _, ok := other.data[k]; !ok {
			res[k] = struct{}{}
		}
	}

	return &SyncSet[T]{
		data: res,
	}
}

// SymmetricDifference 对称差集 只在 s 或只在 other 中的元素 (A ^ B)
func (s *SyncSet[T]) SymmetricDifference(other *SyncSet[T]) *SyncSet[T] {
	first, second := s, other
	if uintptr(unsafe.Pointer(s)) > uintptr(unsafe.Pointer(other)) {
		first, second = other, s
	}
	first.lock.RLock()
	defer first.lock.RUnlock()
	if first != second {
		second.lock.RLock()
		defer second.lock.RUnlock()
	}

	res := make(map[T]struct{}, len(s.data))
	for k := range s.data {
		if _, ok := other.data[k]; !ok {
			res[k] = struct{}{}
		}
	}

	for k := range other.data {
		if _, ok := s.data[k]; !ok {
			res[k] = struct{}{}
		}
	}
	return &SyncSet[T]{
		data: res,
	}
}
