package operations

import "context"

// acquireBatchSlot 在获取并发槽时响应取消；返回 false 表示不应再启动新任务。
func acquireBatchSlot(ctx context.Context, sem chan struct{}) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case sem <- struct{}{}:
	}
	// 取消与槽位同时就绪时，select 可能选择槽位；再次检查避免启动新任务。
	if ctx.Err() != nil {
		<-sem
		return false
	}
	return true
}
