// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"strings"
)

func init() {
	acpLaunchFingerprint = acpProfileFingerprint
}

// Fingerprint the resolved, persistent launch inputs, not the session (grants,
// timestamps, per-turn model selections) or display metadata. The image includes
// the registry launcher version. encoding/json sorts map keys; only the final
// digest is kept by the supervisor, never a copy of the launch environment.
func acpProfileFingerprint(profile map[string]any) string {
	setup, ok := profile["setup"].(acpSetup)
	if !ok || setup.ID == "" {
		return ""
	}
	key, base := "api_key", "base_url"
	if setup.ModelProvider == "zakura" {
		key, base = "zakura_api_key", "zakura_base_url"
	}
	value := func(name string) string { return strings.TrimSpace(setup.Managed[name]) }
	inputs := []any{
		setup.ID, setup.SetupMode, setup.ModelProvider, value(base), acpManagedDigest([]byte(value(key))),
		value("provider"), value("model"), setup.PinnedVersion, profile["image"], profile["command"],
		profile["args"], profile["env"], profile["forceHttpMcp"],
	}
	if setup.trustCursorWorkspace() {
		inputs = append(inputs, "--trust")
	}
	encoded, err := json.Marshal(inputs)
	if err != nil {
		return ""
	}
	return acpManagedDigest(encoded)
}
