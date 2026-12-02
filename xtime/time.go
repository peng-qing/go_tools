package xtime

import (
	"sync"
	"sync/atomic"
	"time"
)

var (
	// 默认全局时间 处理需要统一服务器时间的部分场景
	gTime *Time
	// 只初始化一次
	gTimeOnce sync.Once
)

const (
	// 默认格式化时间 到秒
	defaultFormatLayoutSec = "2006-01-02 15:04:05"
)

func init() {
	gTimeOnce.Do(func() {
		gTime = NewTime()
	})
}

// Time 处理系统时间+offset(毫秒级)偏移
type Time struct {
	offset int64 // 偏移时间(毫秒)
}

// NewTime 创建默认时间
func NewTime() *Time {
	return &Time{
		offset: 0,
	}
}

// AddOffset 累计偏移时间(毫秒)
func (t *Time) AddOffset(delta int64) {
	atomic.AddInt64(&t.offset, delta)
}

// SetOffset 设置时间偏移(毫秒)
func (t *Time) SetOffset(offset int64) {
	atomic.StoreInt64(&t.offset, offset)
}

// ResetOffset 重置偏移时间
func (t *Time) ResetOffset() {
	atomic.StoreInt64(&t.offset, 0)
}

// Now 转为最新时间
func (t *Time) Now() time.Time {
	return time.Now().Add(time.Duration(atomic.LoadInt64(&t.offset)) * time.Millisecond)
}

// XNow 获取服务当前时间
func XNow() time.Time {
	return gTime.Now()
}

// 获取服务当前时间戳 (秒)
func XNowSecond() int64 {
	return XNow().Unix()
}

// 获取服务当前时间戳 (毫秒)
func XNowMillisecond() int64 {
	return XNow().UnixMilli()
}

// TimestampToStr 时间戳转字符串
func TimestampToStr(t int64, format string) string {
	if format == "" {
		format = defaultFormatLayoutSec
	}
	return time.Unix(t, 0).Format(format)
}

// XNowToStr 获取服务当前时间的字符串形式
func XNowToStr(format string) string {
	if format == "" {
		format = defaultFormatLayoutSec
	}
	return XNow().Format(format)
}

// XNowMinute 获取服务当前分钟
func XNowMinute() int {
	return XNow().Minute()
}

// XNowMinute 获取服务当前小时
func XNowHour() int {
	return XNow().Hour()
}

// XCurrentHour 获取服务当前整点
func XCurrentHour() time.Time {
	now := XNow()
	return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
}

// XCurrentHour 获取服务下一整点
func XNextHour() time.Time {
	now := XNow().Add(time.Hour)
	return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
}

// XNowDay 获取服务当前天
func XNowDay() int {
	return XNow().Day()
}

// XCurrentDay 获取服务当前天(0点)
func XCurrentDay() time.Time {
	now := XNow()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// XCurrentDay 获取服务下一天(0点)
func XNextDay() time.Time {
	now := XNow()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// XCurrentWeek 获取服务当前周(周一 00:00:00)
func XCurrentWeek() time.Time {
	now := XNow()
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	newDate := now.AddDate(0, 0, -weekday+1)
	return time.Date(newDate.Year(), newDate.Month(), newDate.Day(), 0, 0, 0, 0, newDate.Location())
}

// XNextWeek 下周一 00:00:00（周一到周日均返回下一个周一）
func XNextWeek() time.Time {
	now := XNow()
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7 // Sunday = 7
	}
	daysUntilNextMonday := 8 - weekday // Monday=1→7, Tue=2→6, ..., Sun=7→1
	nextMonday := now.AddDate(0, 0, daysUntilNextMonday)
	return time.Date(nextMonday.Year(), nextMonday.Month(), nextMonday.Day(), 0, 0, 0, 0, nextMonday.Location())
}

// XNowMonth 获取系统当天月
func XNowMonth() int {
	return int(XNow().Month())
}

// XCurrentMonth 当前月 (1号 00:00:00)
func XCurrentMonth() time.Time {
	now := XNow()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// NextMonth 下个月开始时间 (1号 00:00:00)
func XNextMonth() time.Time {
	now := XNow().AddDate(0, 1, 0)
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// 获取指定月的天数
func GetDayOfMonth(year, month int) (days int) {
	switch month {
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			days = 29
		} else {
			days = 28
		}
	case 4, 6, 9, 11:
		days = 30
	default:
		days = 31
	}
	return
}

// 获取服务当前时间所在月的天数
func XGetDayOfCurrentMonth() int {
	now := XNow()
	return GetDayOfMonth(now.Year(), int(now.Month()))
}

// XNowYear 获取服务当前年
func XNowYear() int {
	return XNow().Year()
}
