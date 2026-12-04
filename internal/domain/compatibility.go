package domain

// Increment only for a breaking control/agent contract change, independently of releases.
const AgentProtocol = 1

type Compatibility struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

func AgentCompatibility(protocol int, version string) Compatibility {
	if protocol == 0 {
		// Audited legacy releases share the v1 contract, including sensitive_policy.
		switch version {
		case "0.3.6", "0.3.7", "0.3.8", "0.3.9", "0.3.10", "0.3.11":
			protocol = 1
		default:
			return Compatibility{"unknown", "Agent does not report a protocol and is not in the audited legacy compatibility table. Update the agent to verify compatibility."}
		}
	}
	if protocol < AgentProtocol {
		return Compatibility{"incompatible", "Agent protocol is too old. Agent update required; use self-update below."}
	}
	if protocol > AgentProtocol {
		return Compatibility{"incompatible", "Agent protocol is newer than this server supports. Update the server."}
	}
	return Compatibility{"compatible", "Agent protocol matches the server contract (v1)."}
}
