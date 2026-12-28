//go:build !windows

package ui

import tea "charm.land/bubbletea/v2"

func NewProgram(m tea.Model, opts ...tea.ProgramOption) *tea.Program {
	return tea.NewProgram(m, opts...)
}
func Run(p *tea.Program) error { _, err := p.Run(); return err }
