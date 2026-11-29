package service

import (
	"errors"
	"fmt"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Registry struct {
	modules map[string]map[int]domain.Module
}

var errGameNotRegistered = errors.New("game is not registered")

func NewRegistry(modules ...domain.Module) (*Registry, error) {
	registry := &Registry{modules: make(map[string]map[int]domain.Module, len(modules))}
	for _, module := range modules {
		definition := module.Definition()
		if definition.ID == "" || definition.RulesVersion < 1 || definition.MinPlayers < 1 || definition.MaxPlayers < definition.MinPlayers || definition.Duration < 0 {
			return nil, fmt.Errorf("register game: invalid definition %+v", definition)
		}
		versions := registry.modules[definition.ID]
		if versions == nil {
			versions = make(map[int]domain.Module)
			registry.modules[definition.ID] = versions
		}
		if _, found := versions[definition.RulesVersion]; found {
			return nil, fmt.Errorf("register game: duplicate ID %q version %d", definition.ID, definition.RulesVersion)
		}
		versions[definition.RulesVersion] = module
	}
	return registry, nil
}

func (r *Registry) Find(id string, version int) (domain.Module, error) {
	module, found := r.modules[id][version]
	if !found {
		return nil, fmt.Errorf("find game: unknown ID %q version %d", id, version)
	}
	return module, nil
}

func (r *Registry) ForCapacity(id string, capacity int) (domain.Module, error) {
	versions, found := r.modules[id]
	if !found {
		return nil, errGameNotRegistered
	}
	var chosen domain.Module
	latest := 0
	for version, module := range versions {
		definition := module.Definition()
		if version > latest && capacity >= definition.MinPlayers && capacity <= definition.MaxPlayers {
			chosen, latest = module, version
		}
	}
	if chosen == nil {
		return nil, domain.ErrCapacity
	}
	return chosen, nil
}
