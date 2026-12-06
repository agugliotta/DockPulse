package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dockpulse/dockpulse/internal/domain"
)

type Plan struct {
	Target   string   `json:"target"`
	Scope    string   `json:"scope"`
	Steps    []string `json:"steps"`
	Warnings []string `json:"warnings,omitempty"`
}
type Updater struct {
	Docker              Runner
	AllowedComposeRoots []string
	SelfUpdate          SelfUpdateConfig
}

type SelfUpdateConfig struct {
	Enabled       bool
	Directory     string
	Project       string
	Service       string
	TargetVersion string
	ComposeFile   string
	EnvFile       string
}

func (u Updater) DryRun(ctx context.Context, req domain.ActionRequest) (Plan, error) {
	in, err := u.inspect(ctx, req.ContainerID)
	if err != nil {
		return Plan{}, err
	}
	if err = validateManaged(in, req.SensitivePolicy); err != nil {
		return Plan{}, err
	}
	if in.Config.Labels["com.docker.compose.project"] != "" {
		return u.composePlan(ctx, in, req.Scope, req.SensitivePolicy)
	}
	return u.runPlan(in)
}

func (u Updater) Execute(ctx context.Context, req domain.ActionRequest, logf func(string, string)) error {
	if !req.Confirm {
		return fmt.Errorf("explicit confirmation required")
	}
	in, err := u.inspect(ctx, req.ContainerID)
	if err != nil {
		return err
	}
	if err = validateManaged(in, req.SensitivePolicy); err != nil {
		return err
	}
	if in.Config.Labels["com.docker.compose.project"] != "" {
		plan, err := u.composePlan(ctx, in, req.Scope, req.SensitivePolicy)
		if err != nil {
			return err
		}
		for _, step := range plan.Steps {
			logf("info", step)
		}
		return u.executeCompose(ctx, in, req.Scope, req.SensitivePolicy)
	}
	plan, err := u.runPlan(in)
	if err != nil {
		return err
	}
	for _, step := range plan.Steps {
		logf("info", step)
	}
	return u.executeRun(ctx, in, logf)
}

func (u Updater) SelfUpdatePlan(targetVersion string) (Plan, error) {
	cfg := u.SelfUpdate
	if !cfg.Enabled {
		return Plan{}, fmt.Errorf("self-update is disabled; set DOCKPULSE_SELF_UPDATE_ENABLED=true on this agent")
	}
	if cfg.Directory == "" || cfg.Project == "" || cfg.Service == "" {
		return Plan{}, fmt.Errorf("self-update requires DOCKPULSE_SELF_UPDATE_DIR, DOCKPULSE_SELF_UPDATE_PROJECT and DOCKPULSE_SELF_UPDATE_SERVICE")
	}
	if targetVersion == "" {
		targetVersion = cfg.TargetVersion
	}
	if targetVersion == "" {
		targetVersion = "latest"
	}
	return Plan{Target: cfg.Project + "/" + cfg.Service, Scope: "self-update", Steps: []string{"Use target DockPulse image tag " + targetVersion + " for this update", "Ask Docker Compose to download the newest image for service " + cfg.Service, "Recreate only service " + cfg.Service + " from " + cfg.Directory, "Expect the agent to briefly disconnect while Docker replaces it"}, Warnings: []string{"self-update is opt-in and depends on the host Compose file using DOCKPULSE_AGENT_VERSION (or legacy DOCKPULSE_VERSION) in the image tag"}}, nil
}

func (u Updater) ExecuteSelfUpdate(ctx context.Context, targetVersion string, logf func(string, string)) error {
	plan, err := u.SelfUpdatePlan(targetVersion)
	if err != nil {
		return err
	}
	if targetVersion == "" {
		targetVersion = u.SelfUpdate.TargetVersion
	}
	if targetVersion == "" {
		targetVersion = "latest"
	}
	for _, step := range plan.Steps {
		logf("info", step)
	}
	cfg := u.SelfUpdate
	file, envFile := cfg.ComposeFile, cfg.EnvFile
	if file == "" {
		file = filepath.Join(cfg.Directory, "deploy/docker-compose.agent.yml")
	}
	if envFile == "" {
		envFile = filepath.Join(cfg.Directory, "deploy/agent.env")
	}
	base := []string{"compose", "--project-directory", cfg.Directory, "--env-file", envFile, "-f", file, "-p", cfg.Project}
	env := []string{"DOCKPULSE_AGENT_VERSION=" + targetVersion, "DOCKPULSE_VERSION=" + targetVersion, "DOCKPULSE_UPDATE_VERSION=" + targetVersion}
	if _, err = u.runDocker(ctx, env, append(append([]string{}, base...), "pull", cfg.Service)...); err != nil {
		return err
	}
	_, err = u.runDocker(ctx, env, append(append([]string{}, base...), "up", "-d", "--no-deps", cfg.Service)...)
	return err
}

func (u Updater) runDocker(ctx context.Context, env []string, args ...string) ([]byte, error) {
	if r, ok := u.Docker.(EnvRunner); ok {
		return r.RunWithEnv(ctx, env, args...)
	}
	return u.Docker.Run(ctx, args...)
}

func (u Updater) inspect(ctx context.Context, id string) (inspectContainer, error) {
	raw, err := u.Docker.Run(ctx, "inspect", id)
	if err != nil {
		return inspectContainer{}, err
	}
	var v []inspectContainer
	if err = json.Unmarshal(raw, &v); err != nil || len(v) != 1 {
		return inspectContainer{}, fmt.Errorf("invalid docker inspect response")
	}
	return v[0], nil
}

func validateManaged(in inspectContainer, policy map[string]bool) error {
	labels := in.Config.Labels
	if labels["io.dockpulse.manage"] == "false" {
		return fmt.Errorf("management disabled by label")
	}
	sensitive := isSensitive(in.Name, in.Config.Image, labels)
	key := in.ID
	if labels["com.docker.compose.project"] != "" {
		key = labels["com.docker.compose.service"]
	}
	allowed, overridden := policy[key]
	if !overridden {
		allowed = labels["io.dockpulse.allow-sensitive"] == "true"
	}
	if sensitive && !allowed {
		return fmt.Errorf("sensitive workload updates require permission in the manager")
	}
	if labels["com.docker.compose.project"] == "" && labels["io.dockpulse.manage"] != "true" {
		return fmt.Errorf("docker-run container requires io.dockpulse.manage=true")
	}
	return nil
}

func (u Updater) composePlan(ctx context.Context, in inspectContainer, scope string, policy map[string]bool) (Plan, error) {
	l := in.Config.Labels
	project, service, dir := l["com.docker.compose.project"], l["com.docker.compose.service"], l["com.docker.compose.project.working_dir"]
	if project == "" || service == "" || dir == "" {
		return Plan{}, fmt.Errorf("incomplete Compose metadata")
	}
	if err := u.validateDir(dir); err != nil {
		return Plan{}, err
	}
	if scope == "" {
		scope = "service"
	}
	if scope != "service" && scope != "stack" {
		return Plan{}, fmt.Errorf("Compose scope must be service or stack")
	}
	base := composeArgs(in)
	configArgs := append(base, "config", "--format", "json")
	if scope == "service" {
		configArgs = append(configArgs, service)
	}
	raw, err := u.Docker.Run(ctx, configArgs...)
	if err != nil {
		return Plan{}, fmt.Errorf("enumerate Compose services: %w", err)
	}
	var config struct {
		Services map[string]struct {
			Image  string            `json:"image"`
			Labels map[string]string `json:"labels"`
		} `json:"services"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return Plan{}, fmt.Errorf("decode Compose services: %w", err)
	}
	var services []string
	for name, serviceConfig := range config.Services {
		if scope == "service" && name != service {
			continue
		}
		member := inspectContainer{}
		member.Name = name
		member.Config.Image = serviceConfig.Image
		member.Config.Labels = serviceConfig.Labels
		if member.Config.Labels == nil {
			member.Config.Labels = map[string]string{}
		}
		member.Config.Labels["com.docker.compose.project"] = project
		member.Config.Labels["com.docker.compose.service"] = name
		if err := validateManaged(member, policy); err != nil {
			return Plan{}, fmt.Errorf("Compose service %s: %w", name, err)
		}
		services = append(services, name)
	}
	if err := u.validateComposeContract(ctx, in, services); err != nil {
		return Plan{}, err
	}
	sort.Strings(services)
	if len(services) == 0 {
		return Plan{}, fmt.Errorf("Compose configuration contains no services in the requested scope")
	}
	target := project
	if scope == "service" {
		target += "/" + service
	}
	suffix, upSuffix := "", ""
	if scope == "service" {
		suffix = " " + service
		upSuffix = " --no-deps " + service
	}
	return Plan{Target: target, Scope: scope, Steps: []string{"Update scope: " + scope + " " + target, "Services that may be recreated: " + strings.Join(services, ", "), "Download the newest image for the selected service(s) without changing anything yet", "Run Docker Compose from " + dir + " to recreate the selected service(s)", "After the update, refresh inventory and compare the new local digest against the registry digest"}, Warnings: []string{"Compose keeps volumes and bind mounts, but DockPulse does not verify application-level health after the container starts", "Equivalent commands: docker compose pull" + suffix + " && docker compose up -d" + upSuffix}}, nil
}

// Compose's deployed hash catches lost interpolation inputs and other config drift.
func (u Updater) validateComposeContract(ctx context.Context, in inspectContainer, services []string) error {
	type deployment struct{ hash, version string }
	fromLabels := func(labels map[string]string) deployment {
		return deployment{labels["com.docker.compose.config-hash"], composeVersion(labels["com.docker.compose.version"])}
	}
	deployed := map[string]deployment{in.Config.Labels["com.docker.compose.service"]: fromLabels(in.Config.Labels)}
	if len(services) > 1 {
		ids, err := u.Docker.Run(ctx, "ps", "-aq", "--filter", "label=com.docker.compose.project="+in.Config.Labels["com.docker.compose.project"])
		if err != nil {
			return fmt.Errorf("read deployed Compose services: %w", err)
		}
		if len(strings.Fields(string(ids))) > 0 {
			raw, err := u.Docker.Run(ctx, append([]string{"inspect"}, strings.Fields(string(ids))...)...)
			if err != nil {
				return err
			}
			var members []inspectContainer
			if err := json.Unmarshal(raw, &members); err != nil {
				return err
			}
			for _, member := range members {
				name := member.Config.Labels["com.docker.compose.service"]
				current := fromLabels(member.Config.Labels)
				if previous, exists := deployed[name]; exists {
					if previous.hash != current.hash {
						return fmt.Errorf("Compose replicas have different deployed configurations for %s", name)
					}
					if previous.version != current.version {
						current.version = "" // No single deployed version for this service.
					}
				}
				deployed[name] = current
			}
		}
	}
	for _, service := range services {
		previous := deployed[service]
		if previous.hash == "" {
			return fmt.Errorf("deployed Compose config hash unavailable for %s; cannot verify interpolation context", service)
		}
		raw, err := u.Docker.Run(ctx, append(composeArgs(in), "--profile", "*", "config", "--hash", service)...)
		if err != nil {
			return fmt.Errorf("verify Compose configuration: %w", err)
		}
		fields := strings.Fields(string(raw))
		if len(fields) != 2 || fields[0] != service || fields[1] != previous.hash {
			if len(fields) == 2 && fields[0] == service && previous.version != "" {
				rawVersion, err := u.Docker.Run(ctx, "compose", "version", "--short")
				if current := composeVersion(string(rawVersion)); err == nil && current != "" && current != previous.version {
					return fmt.Errorf("Compose configuration differs from deployed service %s (deployed with Compose %s; agent uses Compose %s); different versions can compute different hashes, and configuration drift cannot be ruled out. Review the original configuration and environment, then reconcile the service with the agent's Compose version before retrying", service, previous.version, current)
				}
			}
			return fmt.Errorf("Compose configuration differs from deployed service %s; restore its original environment and config before updating", service)
		}
	}
	return nil
}

// Version strings are used only for diagnostics, never to accept a hash mismatch.
var composeVersionPattern = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)(?:\+[0-9A-Za-z.-]+)?$`)

func composeVersion(raw string) string {
	if parts := composeVersionPattern.FindStringSubmatch(strings.TrimSpace(raw)); parts != nil {
		return parts[1]
	}
	return ""
}

func (u Updater) validateDir(dir string) error {
	return validateComposeDir(dir, u.AllowedComposeRoots)
}
func composeArgs(in inspectContainer) []string {
	l := in.Config.Labels
	args := []string{"compose", "--project-directory", l["com.docker.compose.project.working_dir"], "-p", l["com.docker.compose.project"]}
	for _, file := range strings.Split(l["com.docker.compose.project.config_files"], ",") {
		if file != "" {
			args = append(args, "-f", file)
		}
	}
	for _, file := range strings.Split(l["com.docker.compose.project.environment_file"], ",") {
		if file != "" {
			args = append(args, "--env-file", file)
		}
	}
	return args
}
func (u Updater) executeCompose(ctx context.Context, in inspectContainer, scope string, policy map[string]bool) error {
	l := in.Config.Labels
	service := l["com.docker.compose.service"]
	base := composeArgs(in)
	pull := append(append([]string{}, base...), "pull")
	up := append(append([]string{}, base...), "up", "-d")
	if scope != "stack" {
		pull = append(pull, service)
		up = append(up, "--no-deps", service)
	}
	if _, err := u.Docker.Run(ctx, pull...); err != nil {
		return err
	}
	// Pull can take minutes; do not apply configuration edited while it was running.
	if _, err := u.composePlan(ctx, in, scope, policy); err != nil {
		return err
	}
	_, err := u.Docker.Run(ctx, up...)
	return err
}

func (u Updater) runPlan(in inspectContainer) (Plan, error) {
	args, warnings, err := createArgs(in, strings.TrimPrefix(in.Name, "/"))
	if err != nil {
		return Plan{}, err
	}
	safe := redactArgs(args)
	return Plan{Target: strings.TrimPrefix(in.Name, "/"), Scope: "container", Steps: []string{"Download the newest image for " + in.Config.Image, "Stop the current container and keep it temporarily as a rollback candidate", "Create a replacement container with the same supported ports, mounts, labels and environment", "Start the replacement and verify Docker reports it running", "Remove the rollback candidate only after the replacement starts"}, Warnings: append(warnings, "Equivalent create command: docker "+strings.Join(safe, " "))}, nil
}

func createArgs(in inspectContainer, name string) ([]string, []string, error) {
	if err := validateRunContract(in); err != nil {
		return nil, nil, err
	}
	if in.HostConfig.AutoRemove {
		return nil, nil, fmt.Errorf("containers created with --rm cannot be updated safely because stopping deletes the rollback candidate")
	}
	if in.HostConfig.PublishAllPorts {
		return nil, nil, fmt.Errorf("containers using publish-all cannot preserve dynamically assigned host ports safely")
	}
	if len(in.HostConfig.Links) > 0 {
		return nil, nil, fmt.Errorf("containers using legacy links are not safely reconstructable")
	}
	a := []string{"create", "--name", name}
	var warnings []string
	for _, e := range in.Config.Env {
		a = append(a, "--env", e)
	}
	keys := make([]string, 0, len(in.Config.Labels))
	for k := range in.Config.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a = append(a, "--label", k+"="+in.Config.Labels[k])
	}
	for _, b := range in.HostConfig.Binds {
		a = append(a, "--volume", b)
	}
	for _, m := range in.Mounts {
		if m.Type == "tmpfs" {
			continue
		}
		if m.Type != "bind" && m.Type != "volume" {
			return nil, nil, fmt.Errorf("mount type %q at %s is not safely reconstructable", m.Type, m.Destination)
		}
		found := false
		for _, b := range in.HostConfig.Binds {
			if bindDestination(b) == m.Destination {
				found = true
				break
			}
		}
		if found {
			continue
		}
		source := m.Source
		if m.Type == "volume" && m.Name != "" {
			source = m.Name
		}
		spec := source + ":" + m.Destination
		var modes []string
		if !m.RW {
			modes = append(modes, "ro")
		}
		if m.Type == "bind" && m.Propagation != "" {
			modes = append(modes, m.Propagation)
		}
		if len(modes) > 0 {
			spec += ":" + strings.Join(modes, ",")
		}
		a = append(a, "--volume", spec)
	}
	tmpfsDestinations := make([]string, 0, len(in.HostConfig.Tmpfs))
	for destination := range in.HostConfig.Tmpfs {
		tmpfsDestinations = append(tmpfsDestinations, destination)
	}
	sort.Strings(tmpfsDestinations)
	for _, destination := range tmpfsDestinations {
		spec := destination
		if options := in.HostConfig.Tmpfs[destination]; options != "" {
			spec += ":" + options
		}
		a = append(a, "--tmpfs", spec)
	}
	ports := make([]string, 0, len(in.HostConfig.PortBindings))
	for p := range in.HostConfig.PortBindings {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	for _, p := range ports {
		for _, b := range in.HostConfig.PortBindings[p] {
			if b.HostPort == "" {
				return nil, nil, fmt.Errorf("port %s has no stable host port", p)
			}
			host := b.HostPort
			if b.HostIP != "" {
				host = b.HostIP + ":" + host
			}
			a = append(a, "--publish", host+":"+p)
		}
	}
	if rp := in.HostConfig.RestartPolicy.Name; rp != "" && rp != "no" {
		if rp == "on-failure" && in.HostConfig.RestartPolicy.MaximumRetryCount > 0 {
			rp += ":" + strconv.Itoa(in.HostConfig.RestartPolicy.MaximumRetryCount)
		}
		a = append(a, "--restart", rp)
	}
	if in.HostConfig.Privileged {
		a = append(a, "--privileged")
		warnings = append(warnings, "container is privileged")
	}
	if in.HostConfig.ReadonlyRootfs {
		a = append(a, "--read-only")
	}
	for _, c := range in.HostConfig.CapAdd {
		a = append(a, "--cap-add", c)
	}
	for _, c := range in.HostConfig.CapDrop {
		a = append(a, "--cap-drop", c)
	}
	if in.HostConfig.ShmSize > 0 {
		a = append(a, "--shm-size", strconv.FormatInt(in.HostConfig.ShmSize, 10))
	}
	if in.HostConfig.LogConfig.Type != "" {
		a = append(a, "--log-driver", in.HostConfig.LogConfig.Type)
	}
	logKeys := make([]string, 0, len(in.HostConfig.LogConfig.Config))
	for key := range in.HostConfig.LogConfig.Config {
		logKeys = append(logKeys, key)
	}
	sort.Strings(logKeys)
	for _, key := range logKeys {
		a = append(a, "--log-opt", key+"="+in.HostConfig.LogConfig.Config[key])
	}
	if in.Config.WorkingDir != "" {
		a = append(a, "--workdir", in.Config.WorkingDir)
	}
	if in.Config.User != "" {
		a = append(a, "--user", in.Config.User)
	}
	if in.Config.Hostname != "" && in.Config.Hostname != in.ID && !(len(in.ID) >= 12 && in.Config.Hostname == in.ID[:12]) {
		a = append(a, "--hostname", in.Config.Hostname)
	}
	if in.Config.Domainname != "" {
		a = append(a, "--domainname", in.Config.Domainname)
	}
	if in.Config.StopSignal != "" {
		a = append(a, "--stop-signal", in.Config.StopSignal)
	}
	if in.Config.StopTimeout != nil {
		a = append(a, "--stop-timeout", strconv.Itoa(*in.Config.StopTimeout))
	}
	primaryNetwork, additionalNetworks := networkPlan(in)
	if primaryNetwork != "" && primaryNetwork != "bridge" && primaryNetwork != "default" {
		a = append(a, "--network", primaryNetwork)
	}
	if len(additionalNetworks) > 0 {
		warnings = append(warnings, "additional networks will be connected after creation: "+strings.Join(additionalNetworks, ", "))
	}
	if len(in.Config.Entrypoint) > 0 {
		a = append(a, "--entrypoint", in.Config.Entrypoint[0])
	}
	a = append(a, in.Config.Image)
	if len(in.Config.Entrypoint) > 1 {
		a = append(a, in.Config.Entrypoint[1:]...)
	}
	a = append(a, in.Config.Cmd...)
	return a, warnings, nil
}

func validateRunContract(in inspectContainer) error {
	h := in.HostConfig
	if (h.PidsLimit != nil && *h.PidsLimit > 0) || (h.OomKillDisable != nil && *h.OomKillDisable) || h.BlkioWeight != 0 || h.CpuRealtimePeriod != 0 || h.CpuRealtimeRuntime != 0 || len(h.StorageOpt) > 0 {
		return fmt.Errorf("process, I/O or storage limits cannot yet be preserved safely")
	}
	if (h.Init != nil && *h.Init) || in.Config.Tty || in.Config.OpenStdin || in.Config.StdinOnce {
		return fmt.Errorf("init and interactive settings cannot yet be preserved safely")
	}
	if h.Memory != 0 || h.MemorySwap != 0 || h.MemoryReservation != 0 || h.NanoCpus != 0 || h.CpuShares != 0 || h.CpuQuota != 0 || h.CpuPeriod != 0 || h.CpusetCpus != "" || h.CpusetMems != "" || h.CgroupParent != "" || len(h.Ulimits) > 0 {
		return fmt.Errorf("resource limits cannot yet be preserved safely")
	}
	if len(h.Devices) > 0 || len(h.DeviceRequests) > 0 || len(h.SecurityOpt) > 0 || len(h.Sysctls) > 0 || len(h.GroupAdd) > 0 || h.UsernsMode != "" || h.UTSMode != "" || h.PidMode != "" || (h.Runtime != "" && h.Runtime != "runc") || (h.IpcMode != "" && h.IpcMode != "private") {
		return fmt.Errorf("device, security or namespace settings cannot yet be preserved safely")
	}
	if len(h.Dns) > 0 || len(h.DnsSearch) > 0 || len(h.DnsOptions) > 0 || len(h.ExtraHosts) > 0 {
		return fmt.Errorf("custom DNS and host settings cannot yet be preserved safely")
	}
	if len(in.Config.Healthcheck) > 0 && string(in.Config.Healthcheck) != "null" {
		return fmt.Errorf("healthcheck settings cannot yet be preserved safely")
	}
	for _, raw := range in.NetworkSettings.Networks {
		var endpoint struct {
			Aliases    []string
			IPAMConfig json.RawMessage
		}
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if err := json.Unmarshal(raw, &endpoint); err != nil {
			return fmt.Errorf("invalid network endpoint settings: %w", err)
		}
		if len(endpoint.IPAMConfig) > 0 && string(endpoint.IPAMConfig) != "null" {
			return fmt.Errorf("static network configuration cannot yet be preserved safely")
		}
		for _, alias := range endpoint.Aliases {
			if alias != strings.TrimPrefix(in.Name, "/") && alias != in.ID && !(len(in.ID) >= 12 && alias == in.ID[:12]) {
				return fmt.Errorf("custom network aliases cannot yet be preserved safely")
			}
		}
	}
	for _, mount := range h.Mounts {
		if string(mount["Type"]) != `"bind"` && string(mount["Type"]) != `"volume"` {
			return fmt.Errorf("structured mount type %s cannot yet be preserved safely", mount["Type"])
		}
		for key, value := range mount {
			switch key {
			case "Type", "Source", "Target", "ReadOnly":
				continue
			case "BindOptions":
				var options map[string]json.RawMessage
				if err := json.Unmarshal(value, &options); err != nil {
					return fmt.Errorf("invalid bind options: %w", err)
				}
				for option, setting := range options {
					if option != "Propagation" && string(setting) != "false" && string(setting) != "null" {
						return fmt.Errorf("bind option %s cannot yet be preserved safely", option)
					}
				}
			default:
				if string(value) != "null" && string(value) != "{}" && string(value) != `""` {
					return fmt.Errorf("mount option %s cannot yet be preserved safely", key)
				}
			}
		}
	}
	return nil
}

func bindDestination(spec string) string {
	parts := strings.Split(spec, ":")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

func networkPlan(in inspectContainer) (string, []string) {
	primary := in.HostConfig.NetworkMode
	names := make([]string, 0, len(in.NetworkSettings.Networks))
	for name := range in.NetworkSettings.Networks {
		if name != "bridge" && name != "default" && name != "host" && name != "none" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if primary == "default" || primary == "bridge" {
		return primary, names
	}
	if primary == "" {
		if len(names) == 0 {
			return primary, nil
		}
		primary = names[0]
		names = names[1:]
		return primary, names
	}
	if _, ok := in.NetworkSettings.Networks[primary]; ok {
		additional := names[:0]
		for _, name := range names {
			if name != primary {
				additional = append(additional, name)
			}
		}
		return primary, additional
	}
	if len(names) == 1 {
		return primary, nil
	}
	return primary, names
}
func redactArgs(args []string) []string {
	out := append([]string{}, args...)
	for i := 0; i < len(out)-1; i++ {
		if out[i] == "--env" || out[i] == "--log-opt" {
			key := strings.SplitN(out[i+1], "=", 2)[0]
			out[i+1] = key + "=<redacted>"
		}
	}
	return out
}

func (u Updater) executeRun(ctx context.Context, in inspectContainer, logf func(string, string)) error {
	name := strings.TrimPrefix(in.Name, "/")
	backup := name + ".dockpulse-backup"
	args, _, err := createArgs(in, name)
	if err != nil {
		return err
	}
	logf("info", "pulling "+in.Config.Image)
	if _, err = u.Docker.Run(ctx, "pull", in.Config.Image); err != nil {
		return err
	}
	logf("info", "stopping current container")
	if _, err = u.Docker.Run(ctx, "stop", name); err != nil {
		recoveryCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = u.Docker.Run(recoveryCtx, "start", name)
		return err
	}
	if _, err = u.Docker.Run(ctx, "rename", name, backup); err != nil {
		recoveryCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = u.Docker.Run(recoveryCtx, "start", name)
		return err
	}
	rollback := func(cause error) error {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = u.Docker.Run(rollbackCtx, "rm", "-f", name)
		_, renameErr := u.Docker.Run(rollbackCtx, "rename", backup, name)
		if renameErr != nil {
			return fmt.Errorf("%w; rollback rename failed: %v", cause, renameErr)
		}
		_, startErr := u.Docker.Run(rollbackCtx, "start", name)
		if startErr != nil {
			return fmt.Errorf("%w; rollback start failed: %v", cause, startErr)
		}
		return fmt.Errorf("%w; previous container restored", cause)
	}
	if _, err = u.Docker.Run(ctx, args...); err != nil {
		return rollback(err)
	}
	_, additional := networkPlan(in)
	for _, n := range additional {
		if _, err = u.Docker.Run(ctx, "network", "connect", n, name); err != nil {
			return rollback(err)
		}
	}
	if _, err = u.Docker.Run(ctx, "start", name); err != nil {
		return rollback(err)
	}
	raw, err := u.Docker.Run(ctx, "inspect", "--format", "{{.State.Running}}", name)
	if err != nil || strings.TrimSpace(string(raw)) != "true" {
		if err == nil {
			err = fmt.Errorf("replacement did not reach running state")
		}
		return rollback(err)
	}
	if _, err = u.Docker.Run(ctx, "rm", backup); err != nil {
		logf("warn", "replacement is running but rollback container could not be removed: "+err.Error())
		return nil
	}
	logf("info", "replacement running; rollback candidate removed")
	return nil
}
