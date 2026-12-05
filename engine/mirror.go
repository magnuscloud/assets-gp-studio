package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Image mirrors: clients often block the public internet on CI runners and
// pull through their own registry instead (ECR pull-through cache, Harbor
// proxy project, Artifactory remote repository, Nexus proxy). The engine
// rewrites the registry part of every pinned image and keeps the digest, so
// the mirror serves exactly the image that was reviewed.

// Mirror maps a public registry to the user's mirror prefix.
type Mirror struct{ From, To string }

// PulledImage is an image the pipeline pulls, after mirroring.
type PulledImage struct {
	Key      string // key in tools.yaml
	Use      string // "tool" or "base"
	Source   string // public registry host, e.g. docker.io
	Ref      string // reference the pipeline uses
	Mirrored bool
}

func mirrorsFrom(cfg map[string]any) map[string]string {
	out := map[string]string{}
	m, _ := lookup(cfg, "mirror.registries").(map[string]any)
	for k, v := range m {
		if s, ok := v.(string); ok && s != "" {
			out[k] = strings.TrimSuffix(s, "/")
		}
	}
	return out
}

func sortedMirrors(m map[string]string) []Mirror {
	var out []Mirror
	for k, v := range m {
		out = append(out, Mirror{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

// splitHost splits "docker.io/library/node:tag@digest" into host and rest.
func splitHost(ref string) (string, string) {
	host, rest, _ := strings.Cut(ref, "/")
	return host, rest
}

// mirrorRef rewrites an image reference through the mirrors, if one matches.
func mirrorRef(ms []Mirror, ref string) string {
	src, rest := splitHost(ref)
	for _, m := range ms {
		if m.From == src {
			return m.To + "/" + rest
		}
	}
	return ref
}

// hostOf returns the host part of a mirror prefix such as harbor.example.com/proxy.
func hostOf(prefix string) string { h, _ := splitHost(prefix); return h }

// mirrorSources are the public registries a mirror can stand in for.
var mirrorSources = []string{"docker.io", "ghcr.io", "gcr.io", "quay.io", "public.ecr.aws", "mcr.microsoft.com", "registry.k8s.io"}

// checkMirrors validates mirror settings that JSON Schema cannot express.
func (c *Catalog) checkMirrors(cfg map[string]any) error {
	m := mirrorsFrom(cfg)
	login, _ := lookup(cfg, "mirror.login").(string)
	required, _ := lookup(cfg, "mirror.required").(bool)
	var probs []Problem
	for _, k := range sortedMirrors(m) {
		if !slices.Contains(mirrorSources, k.From) {
			probs = append(probs, Problem{"mirror.registries." + k.From, fmt.Sprintf("unknown source registry, one of %v", mirrorSources)})
		}
	}
	if (login == "basic" || required) && len(m) == 0 {
		probs = append(probs, Problem{"mirror.registries", "set at least one mirror"})
	}
	if login == "basic" {
		hosts := map[string]bool{}
		for _, v := range m {
			hosts[hostOf(v)] = true
		}
		if len(hosts) > 1 {
			probs = append(probs, Problem{"mirror.registries", "with login basic, all mirrors must be on one host (one robot account)"})
		}
	}
	if len(probs) > 0 {
		return &ConfigError{probs}
	}
	return nil
}

// imagePuller resolves pinned images through the mirrors and records them.
type imagePuller struct {
	tools   Tools
	mirrors map[string]string
	pulled  []PulledImage
	seen    map[string]bool
}

func (ip *imagePuller) pull(use, key string) (string, error) {
	pins := ip.tools.Images
	if use == "base" {
		pins = ip.tools.BaseImages
	}
	pin, ok := pins[key]
	if !ok {
		return "", fmt.Errorf("tools.yaml: unknown %s image %q", use, key)
	}
	src, _ := splitHost(pin.ref())
	ref := mirrorRef(sortedMirrors(ip.mirrors), pin.ref())
	mirrored := ref != pin.ref()
	if !ip.seen[use+"/"+key] {
		ip.seen[use+"/"+key] = true
		ip.pulled = append(ip.pulled, PulledImage{key, use, src, ref, mirrored})
	}
	return ref, nil
}

// direct lists public registries still used, with the images that use them.
func (ip *imagePuller) direct() map[string][]string {
	out := map[string][]string{}
	for _, im := range ip.pulled {
		if !im.Mirrored {
			out[im.Source] = append(out[im.Source], im.Key)
		}
	}
	return out
}

func describeDirect(d map[string][]string) string {
	var hosts []string
	for h := range d {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	var parts []string
	for _, h := range hosts {
		parts = append(parts, fmt.Sprintf("%s (%s)", h, strings.Join(d[h], ", ")))
	}
	return strings.Join(parts, "; ")
}
