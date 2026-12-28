package modules

import (
	"context"
	"log"
	"time"
)

// BeforeStop is a command run inside a module's container before the platform
// stops or replaces it, for a module that holds people's work in memory.
type BeforeStop struct {
	Service string   `yaml:"service"`
	Command []string `yaml:"command"`
}

type execFunc func(ctx context.Context, container string, args ...string) (string, error)

// runBeforeStop runs the module's hook, if it has one. A failure is logged and
// no more: a broken module must still be stoppable.
func runBeforeStop(ctx context.Context, manifest *Manifest, container func(service string) string, exec execFunc) {
	if manifest == nil || manifest.BeforeStop == nil || len(manifest.BeforeStop.Command) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := exec(ctx, container(manifest.BeforeStop.Service), manifest.BeforeStop.Command...); err != nil {
		log.Printf("module %s: before stopping: %v", manifest.ID, err)
	}
}

// beforeStop does the same for an installed module whose container is running,
// and says whether it did. The module must then be stopped.
func (m *Manager) beforeStop(ctx context.Context, moduleID string) bool {
	manifest, _ := m.registry.Get(moduleID)
	if manifest == nil || manifest.BeforeStop == nil {
		return false
	}
	engine, err := m.DockerFor(ctx, moduleID)
	if err != nil || !engine.ContainerRunning(ctx, m.ContainerName(moduleID, manifest.BeforeStop.Service)) {
		return false
	}
	runBeforeStop(ctx, manifest, func(service string) string { return m.ContainerName(moduleID, service) }, engine.Exec)
	return true
}
