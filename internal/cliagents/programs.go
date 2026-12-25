package cliagents

// Program is a CLI as people see it.
type Program struct {
	ID      CLI    `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"` // in use; empty if none is installed
	// Previous is the version that Hold goes back to, if there is one.
	Previous string `json:"previous,omitempty"`
	// Installing is set while Kami installs it or looks for a newer version.
	Installing bool `json:"installing"`
	// Channels tells whether it can work for channels.
	Channels bool `json:"channels"`
}

// Overview lists the supported CLIs. It asks no vendor.
func (i *Installs) Overview() ([]Program, error) {
	state, err := i.Store.Read()
	if err != nil {
		return nil, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	all := make([]Program, 0, len(specs))
	for _, spec := range specs {
		installed := state.Installed[spec.ID]
		program := Program{ID: spec.ID, Name: spec.Name, Version: installed.Version, Installing: i.jobs[spec.ID] != nil, Channels: !spec.Terminals}
		if installed.Version != "" {
			program.Previous = i.goesBackTo(spec, installed)
		}
		all = append(all, program)
	}
	return all, nil
}
