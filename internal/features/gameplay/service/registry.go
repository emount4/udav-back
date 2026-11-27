package service

import (
	"fmt"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Registry struct {
	modules map[gameVersion]domain.Module
	latest  map[string]int
}

type gameVersion struct {
	id      string
	version int
}

func NewRegistry(modules ...domain.Module) (*Registry, error) {
	registry := &Registry{modules: make(map[gameVersion]domain.Module, len(modules)), latest: make(map[string]int)}
	for _, module := range modules {
		definition := module.Definition()
		if definition.ID == "" || definition.RulesVersion < 1 || definition.MinPlayers < 1 || definition.MaxPlayers < definition.MinPlayers || definition.Duration < 0 {
			return nil, fmt.Errorf("register game: invalid definition %+v", definition)
		}
		key := gameVersion{id: definition.ID, version: definition.RulesVersion}
		if _, found := registry.modules[key]; found {
			return nil, fmt.Errorf("register game: duplicate ID %q version %d", key.id, key.version)
		}
		registry.modules[key] = module
		registry.latest[key.id] = max(registry.latest[key.id], key.version)
	}
	return registry, nil
}

func (r *Registry) Find(id string, version int) (domain.Module, error) {
	module, found := r.modules[gameVersion{id: id, version: version}]
	if !found {
		return nil, fmt.Errorf("find game: unknown ID %q version %d", id, version)
	}
	return module, nil
}

func (r *Registry) Latest(id string) (domain.Module, error) {
	return r.Find(id, r.latest[id])
}
