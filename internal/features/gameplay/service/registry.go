package service

import (
	"fmt"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Registry struct {
	modules map[string]domain.Module
}

func NewRegistry(modules ...domain.Module) (*Registry, error) {
	registry := &Registry{modules: make(map[string]domain.Module, len(modules))}
	for _, module := range modules {
		definition := module.Definition()
		if definition.ID == "" || definition.MinPlayers < 1 || definition.MaxPlayers < definition.MinPlayers || definition.Duration < 0 {
			return nil, fmt.Errorf("register game: invalid definition %+v", definition)
		}
		if _, found := registry.modules[definition.ID]; found {
			return nil, fmt.Errorf("register game: duplicate ID %q", definition.ID)
		}
		registry.modules[definition.ID] = module
	}
	return registry, nil
}

func (r *Registry) Find(id string) (domain.Module, error) {
	module, found := r.modules[id]
	if !found {
		return nil, fmt.Errorf("find game: unknown ID %q", id)
	}
	return module, nil
}
