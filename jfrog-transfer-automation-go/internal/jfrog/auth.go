package jfrog

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Credentials is what the automation needs from a jf server entry.
type Credentials struct {
	URL         string
	AccessToken string
}

var serverIDLine = regexp.MustCompile(`(?m)^\s*Server ID:\s*(\S+)`)

// ExtractCLIConfig reads a server entry via `jf c show` / `jf c export`.
func ExtractCLIConfig(cli *CLI, serverID string) (Credentials, error) {
	show, err := cli.Run([]string{"c", "show", serverID}, RunOptions{})
	if err != nil {
		return Credentials{}, err
	}
	if show.ReturnCode != 0 {
		msg := fmt.Sprintf("Server ID '%s' not found in JFrog CLI configuration.", serverID)
		if list, lerr := cli.Run([]string{"c", "show"}, RunOptions{}); lerr == nil && list.ReturnCode == 0 {
			var ids []string
			for _, m := range serverIDLine.FindAllStringSubmatch(list.Stdout, -1) {
				ids = append(ids, m[1])
			}
			if len(ids) > 0 {
				msg += "\nAvailable server IDs: " + strings.Join(ids, ", ")
			}
		}
		msg += fmt.Sprintf("\nTo add this server, run: jf c add %s", serverID)
		return Credentials{}, fmt.Errorf("%s", msg)
	}

	export, err := cli.Run([]string{"c", "export", serverID}, RunOptions{})
	if err != nil {
		return Credentials{}, err
	}
	if export.ReturnCode != 0 || export.Stdout == "" {
		reason := export.Stderr
		if reason == "" {
			reason = "Unknown error"
		}
		return Credentials{}, fmt.Errorf("Failed to export JFrog CLI config for server ID '%s'. Error: %s", serverID, reason)
	}

	payload, err := DecodeExport(export.Stdout)
	if err != nil {
		return Credentials{}, fmt.Errorf("Failed to parse JFrog CLI config for server ID '%s': %v", serverID, err)
	}
	return credentialsFromPayload(payload, serverID)
}

// DecodeExport decodes the base64 JSON blob printed by `jf c export`.
func DecodeExport(b64 string) (map[string]any, error) {
	b64 = strings.Join(strings.Fields(b64), "")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(b64, "="))
		if err != nil {
			return nil, err
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func credentialsFromPayload(payload map[string]any, serverID string) (Credentials, error) {
	// Three export shapes are seen in the wild:
	//   1. {"servers": {"<id>": {...}}}
	//   2. {"serverId": "<id>", "url": "...", ...}
	//   3. {"<id>": {...}}
	var server map[string]any
	if servers, ok := payload["servers"].(map[string]any); ok {
		server, _ = servers[serverID].(map[string]any)
	} else if id, _ := payload["serverId"].(string); id == serverID {
		server = payload
	} else {
		server, _ = payload[serverID].(map[string]any)
	}
	if len(server) == 0 {
		return Credentials{}, fmt.Errorf("Server config not found in exported data for server ID '%s'. "+
			"Please verify the server is properly configured: jf c show %s", serverID, serverID)
	}

	str := func(k string) string { s, _ := server[k].(string); return s }
	url := str("artifactoryUrl")
	if url == "" {
		url = str("url")
	}
	url = strings.TrimRight(url, "/")
	token := str("accessToken")
	if token == "" {
		token = str("access_token")
	}
	if url == "" || token == "" {
		var missing []string
		if url == "" {
			missing = append(missing, "url")
		}
		if token == "" {
			missing = append(missing, "accessToken")
		}
		return Credentials{}, fmt.Errorf("Incomplete server config for server ID '%s'. Missing: %s. Please reconfigure: jf c add %s",
			serverID, strings.Join(missing, ", "), serverID)
	}
	return Credentials{URL: url, AccessToken: token}, nil
}
