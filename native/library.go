//go:build ((linux && !android) || (darwin && !ios)) && (amd64 || arm64)

package native

import (
	"fmt"
	"github.com/ebitengine/purego"
)

// The caller caches bindings for process lifetime, including the single
// AudioQueue callback. Resolve missing symbols as startup errors, not panics.
func bind(path string, symbols map[string]any) error {
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return fmt.Errorf("native: %s: %w", path, err)
	}
	for name, fn := range symbols {
		addr, err := purego.Dlsym(h, name)
		if err != nil {
			purego.Dlclose(h)
			return fmt.Errorf("native: %s: %w", name, err)
		}
		purego.RegisterFunc(fn, addr)
	}
	return nil
}
