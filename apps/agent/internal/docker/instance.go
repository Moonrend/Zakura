package docker

import (
	"os"
	"regexp"
	"strings"
)

const instanceLabel = "zakura.runner-instance"

var serverInstance = regexp.MustCompile(`^server-[a-z0-9.-]{1,38}-[0-9a-f]{16}$`)

// Older installs and Compose retain their original container names. They
// must not adopt workloads created by another instance on this Docker daemon.
func instance() string {
	name := os.Getenv("ZAKURA_AGENT_INSTANCE")
	if os.Getenv("ZAKURA_AGENT_LEGACY_DATA") == "1" || !serverInstance.MatchString(name) {
		return ""
	}
	return name
}

func engineName(name string) string {
	if scope := instance(); scope != "" && name != "" {
		return scope + "-" + name
	}
	return name
}

// RPCs use logical names or full IDs. Only the Docker CLI sees the prefix.
func engineRef(ref string) string {
	if fullContainerID.MatchString(ref) || !ValidateArgToken(ref) {
		return ref
	}
	return engineName(ref)
}

func scopedContainer(c ContainerInfo) (ContainerInfo, bool) {
	scope := instance()
	if c.Labels[instanceLabel] != scope {
		return ContainerInfo{}, false
	}
	if scope != "" {
		c.Name = strings.TrimPrefix(c.Name, scope+"-")
	}
	return c, true
}
