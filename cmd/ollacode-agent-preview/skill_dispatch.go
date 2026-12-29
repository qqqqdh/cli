package main

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// dispatchSkill runs "/name args" as a skill when no command has that name,
// as src/repl.js does. Commands always win, so a skill cannot shadow /private.
func (m *chat) dispatchSkill(name, arg string) (tea.Cmd, bool, error) {
	if m.ext == nil || m.media == nil {
		return nil, false, nil
	}
	m.loadSkills()
	s, ok := m.ext.registry.Get(name)
	if !ok {
		return nil, false, nil
	}
	body, err := m.ext.registry.Render(s, arg)
	if err != nil {
		return nil, true, err
	}
	tail := "Follow the skill above for the current context."
	if arg != "" {
		tail = "Follow the skill above. Arguments: " + arg
	}
	if err := m.turns.Submit(body+"\n\n"+tail, false); err != nil {
		return nil, true, err
	}
	cmd := m.start()
	m.note = fmt.Sprintf("⚡ 스킬 %s [%s]", s.Name, s.Source)
	return cmd, true, nil
}
