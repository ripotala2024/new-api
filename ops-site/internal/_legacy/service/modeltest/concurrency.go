package modeltest

import "errors"

// ErrConcurrencyLimit 当 session 并发请求数已达上限时返回。
var ErrConcurrencyLimit = errors.New("session concurrency limit reached")

// acquireSlot 为指定 sessionID 申请一个并发槽位。
// 成功返回 release 函数（defer 调用以释放槽位）；槽满返回 ErrConcurrencyLimit。
// semapool 按 sessionID 懒初始化信号量 channel，容量 = s.d.Concurrency。
func (s *serviceImpl) acquireSlot(sessionID int64) (release func(), err error) {
	val, _ := s.semapool.LoadOrStore(sessionID, make(chan struct{}, s.d.Concurrency))
	ch := val.(chan struct{})
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	default:
		return nil, ErrConcurrencyLimit
	}
}
