package commands

import (
	"fmt"
	"strings"
	"sync"
)

// TerminalProgress 同时实现动态 TTY 进度和有界非 TTY 日志。
type TerminalProgress struct {
	output *Output

	mu          sync.Mutex
	total       int
	current     int
	description string
	started     bool
	done        bool
}

func (p *TerminalProgress) Start(total int, description string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started {
		return
	}
	p.started = true
	p.total = total
	p.description = description
	if p.output.quiet {
		return
	}
	if p.output.dynamic {
		p.renderLocked()
		return
	}
	if total > 0 {
		_, _ = fmt.Fprintf(p.output.message, "开始%s: 共 %d 项\n", description, total)
	} else {
		_, _ = fmt.Fprintf(p.output.message, "开始%s: 总数动态确定\n", description)
	}
}

func (p *TerminalProgress) AddTotal(delta int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.total += delta
	if p.output.dynamic && !p.output.quiet {
		p.renderLocked()
	}
}

func (p *TerminalProgress) Increment() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current++
	if p.output.dynamic && !p.output.quiet {
		p.renderLocked()
	}
}

func (p *TerminalProgress) Done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return
	}
	p.done = true
	if p.output.quiet {
		return
	}
	if p.output.dynamic {
		_, _ = fmt.Fprintln(p.output.message)
		return
	}
	if p.total > 0 {
		_, _ = fmt.Fprintf(p.output.message, "结束%s: 已处理 %d/%d 项\n", p.description, p.current, p.total)
	} else {
		_, _ = fmt.Fprintf(p.output.message, "结束%s: 已处理 %d 项（总数动态确定）\n", p.description, p.current)
	}
}

func (p *TerminalProgress) renderLocked() {
	const width = 40
	if p.total <= 0 {
		_, _ = fmt.Fprintf(p.output.message, "\r%s: 已处理 %d 项（总数未知）", p.description, p.current)
		return
	}
	percent := float64(p.current) / float64(p.total)
	if percent > 1 {
		percent = 1
	}
	filled := int(percent * width)
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	_, _ = fmt.Fprintf(p.output.message, "\r%s: [%s] %.0f%% %d/%d", p.description, bar, percent*100, p.current, p.total)
}
