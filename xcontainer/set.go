package xcontainer

import (
	"iter"
)

// Set 集合
type Set[T comparable] struct {
	data map[T]struct{}
}

// NewSet 创建集合
func NewSet[T comparable]() *Set[T] {
	return &Set[T]{
		data: make(map[T]struct{}),
	}
}

// Empty 判断集合是否为空
func (s *Set[T]) Empty() bool {
	return len(s.data) <= 0
}

// Count 获取集合元素数量
func (s *Set[T]) Count() int {
	return len(s.data)
}

// Clear 清空集合
func (s *Set[T]) Clear() {
	s.data = make(map[T]struct{})
}

// Push 添加值到集合中
func (s *Set[T]) Push(val T) {
	s.data[val] = struct{}{}
}

// Add 添加值到集合中
func (s *Set[T]) Add(values ...T) {
	for _, value := range values {
		s.data[value] = struct{}{}
	}
}

// Remove 从集合中移除某个值
func (s *Set[T]) Remove(val T) {
	delete(s.data, val)
}

// Remove 从集合中移除某个值
func (s *Set[T]) Delete(vals ...T) {
	for _, val := range vals {
		delete(s.data, val)
	}
}

// Value 获取集合的值
func (s *Set[T]) Values() []T {
	values := make([]T, 0, len(s.data))
	for k := range s.data {
		values = append(values, k)
	}
	return values
}

// Contains 判断集合是否包含某个值
func (s *Set[T]) Contains(val T) bool {
	_, ok := s.data[val]
	return ok
}

// Iter 集合迭代器
func (s *Set[T]) Iter() iter.Seq[T] {
	return func(yield func(T) bool) {
		for k := range s.data {
			if !yield(k) {
				return
			}
		}
	}
}

// ForEach 遍历 fn返回false停止遍历
func (s *Set[T]) ForEach(fn func(T) bool) {
	for val := range s.data {
		if !fn(val) {
			return
		}
	}
}

// Range 遍历
func (s *Set[T]) Range(fn func(T)) {
	for val := range s.data {
		fn(val)
	}
}

// Merge 并集
func (s *Set[T]) Merge(s1 *Set[T]) {
	if s1 == nil || s == s1 {
		return
	}
	for _, v := range s1.Values() {
		s.Add(v)
	}
}

// Subtract 去除目标集合元素
func (s *Set[T]) Subtract(other *Set[T]) {
	if other == nil {
		return
	}
	s.Delete(other.Values()...)
}

// Union 并集
func (s *Set[T]) Union(other *Set[T]) *Set[T] {
	merged := make(map[T]struct{}, len(s.data)+len(other.data))
	for k := range s.data {
		merged[k] = struct{}{}
	}
	for k := range other.data {
		merged[k] = struct{}{}
	}

	return &Set[T]{
		data: merged,
	}
}

// Intersect 交集
func (s *Set[T]) Intersect(other *Set[T]) *Set[T] {
	// 遍历更小的集合, 找更大的集合
	lenSelf, lenTarget := len(s.data), len(other.data)
	smaller, larger := s, other
	if lenSelf > lenTarget {
		smaller, larger = other, s
	}
	// 预分配: 最多 smaller 元素个数
	res := make(map[T]struct{}, len(smaller.data))
	for k := range smaller.data {
		if _, ok := larger.data[k]; ok {
			res[k] = struct{}{}
		}
	}

	return &Set[T]{
		data: res,
	}
}

// Difference 差集 在s总不在other中的元素集合
func (s *Set[T]) Difference(other *Set[T]) *Set[T] {
	res := make(map[T]struct{}, len(s.data))
	for k := range s.data {
		if _, ok := other.data[k]; !ok {
			res[k] = struct{}{}
		}
	}

	return &Set[T]{
		data: res,
	}
}

// SymmetricDifference 对称差集 只在 s 或只在 other 中的元素 (A ^ B)
func (s *Set[T]) SymmetricDifference(other *Set[T]) *Set[T] {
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
	return &Set[T]{
		data: res,
	}
}
