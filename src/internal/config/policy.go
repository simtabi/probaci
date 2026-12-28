package config

import (
	"fmt"
	"slices"
	"strings"
)

// Pinned reports whether an image reference names one image for good. The tools
// image has no digest to name: it is built on this machine and never pulled.
func Pinned(ref string) bool {
	return ref == ToolsImage || strings.Contains(ref, "@sha256:")
}

// CheckPinned refuses the first image a job or its services would use that is
// neither pinned by digest nor listed under runner.allow_unpinned.
func (c *Config) CheckPinned() error {
	allowed := func(ref string) bool { return Pinned(ref) || c.UnpinnedAllowed(ref) }
	const what = "is not pinned by digest and runner.unpinned_images is refuse: use image@sha256:<digest>, or list it under runner.allow_unpinned"
	for _, j := range c.Jobs {
		if j.Builtin != "" || j.VM != "" {
			continue
		}
		if ref := c.Image(j); !allowed(ref) {
			return fmt.Errorf("job %q: image %s %s", j.Name, ref, what)
		}
		for _, s := range j.Services {
			if ref := c.Service(s).Image; !allowed(ref) {
				return fmt.Errorf("job %q: the image of service %s, %s, %s", j.Name, s, ref, what)
			}
		}
	}
	for _, h := range c.Hooks {
		if ref := c.Image(Job{Image: h.Image}); h.Run != "" && !allowed(ref) {
			return fmt.Errorf("hook %q: image %s %s", h.Name, ref, what)
		}
	}
	return nil
}

// UnpinnedAllowed reports whether runner.allow_unpinned lists an image: by its
// reference, by its name, or by a folder of the registry it is in.
func (c *Config) UnpinnedAllowed(ref string) bool {
	return slices.ContainsFunc(c.Runner.AllowUnpinned, func(entry string) bool {
		return entry == ref || entry == repository(ref) || strings.HasPrefix(ref, strings.TrimSuffix(entry, "/")+"/")
	})
}

// Service returns a service of the configuration, or the built-in one of that name.
func (c *Config) Service(name string) Service {
	if s, ok := c.Services[name]; ok {
		if s.Ready == nil {
			s.Ready = ServiceImages[name].Ready
		}
		return s
	}
	return ServiceImages[name]
}

// Mirrored returns the reference an image is pulled by. Only names that mean
// Docker Hub go to the mirror: one with a registry of its own stays there.
func (c *Config) Mirrored(ref string) string {
	first, _, path := strings.Cut(ref, "/")
	if c.Runner.Mirror == "" || path && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return ref
	}
	return c.Runner.Mirror + "/" + ref
}

// repository is a reference without its tag and digest.
func repository(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return ref
}
