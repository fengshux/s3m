package operations

// ProgressReporter 接收批量任务进度，不决定具体的终端展示方式。
type ProgressReporter interface {
	Start(total int, description string)
	AddTotal(delta int)
	Increment()
	Done()
}

type nopProgressReporter struct{}

func (nopProgressReporter) Start(int, string) {}
func (nopProgressReporter) AddTotal(int)      {}
func (nopProgressReporter) Increment()        {}
func (nopProgressReporter) Done()             {}

func progressOrNop(reporter ProgressReporter) ProgressReporter {
	if reporter == nil {
		return nopProgressReporter{}
	}
	return reporter
}
