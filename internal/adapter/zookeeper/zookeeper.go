package zookeeper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

const (
	ID       = "zookeeper"
	Version  = definition.SupportedMajor
	Role     = "zookeeper-voter"
	Artifact = "zookeeper"

	CodeTargetRefused        = "target_refused"
	CodeNotInstalled         = "not_installed"
	CodeQuorumAtRisk         = "quorum_at_risk"
	CodeQuorumLost           = "quorum_lost"
	CodeStillAdmitting       = "still_admitting"
	CodeInstanceUnknown      = "instance_unknown"
	CodeConfigurationGone    = "configuration_absent"
	CodeActionUnknown        = "action_unknown"
	CodeActionPortNotLiteral = "action_port_not_literal"
	CodeReadbackUndeclared   = "readback_undeclared"

	payloadPlaceholder = "{payload}"
	configArgument     = "--config"
	myidFile           = "myid"

	installPath    = entry.InstallPath
	catPath        = "/usr/bin/cat"
	ncPath         = "/usr/bin/nc"
	statPath       = "/usr/bin/stat"
	testPath       = "/usr/bin/test"
	quotaFlag      = "-n"
	quotaCountMark = "count="

	defaultPayloadRoot = "/opt/odh/bundles/zookeeper"
	probeAddress       = "127.0.0.1"
	probeTimeout       = "3"
	LiteralActionPort  = "2181"
	ClientPortKey      = "clientPort"
	literalPort        = LiteralActionPort
	clientPortKey      = ClientPortKey
	addressKey         = "clientPortAddress"
	dataDirectoryKey   = "dataDir"
	serverPrefix       = "server."
	stopVerb           = "stop"
	startVerb          = "start"
	stoppingBudget     = 15 * time.Second
	stoppingPoll       = 250 * time.Millisecond
)

type Options struct {
	PayloadRoot string
	Root        string
}

func (a *Adapter) ActionPort() (string, string) {
	return ClientPortKey, LiteralActionPort
}

type Adapter struct {
	declaration definition.Definition
	role        definition.Role
	payloadRoot string
	root        string
}

func Identity() definition.Identity {
	return definition.Identity{ID: ID, Major: Version}
}

func New(declaration definition.Definition, options Options) (*Adapter, error) {
	role, declared := declaration.Role(Role)
	if !declared {
		return nil, fmt.Errorf("zookeeper: the definition declares no %s role", Role)
	}
	payloadRoot := strings.TrimSuffix(options.PayloadRoot, "/")
	if payloadRoot == "" {
		payloadRoot = defaultPayloadRoot
	}
	return &Adapter{
		declaration: declaration,
		role:        role,
		payloadRoot: payloadRoot,
		root:        strings.TrimSuffix(options.Root, "/"),
	}, nil
}

func (a *Adapter) Identity() definition.Identity {
	return Identity()
}

func (a *Adapter) Actions() []adapter.Action {
	return []adapter.Action{
		{Operation: adapter.OperationInstall, Probe: effect.ProbeComponentInstalled, DesiredState: effect.StateInstalled, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationConfigure, Probe: effect.ProbeComponentConfigured, DesiredState: effect.StateConfigured, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationObserve, Probe: effect.ProbeComponentServing, DesiredState: effect.StateServing, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationDrain, Probe: effect.ProbeComponentDrained, DesiredState: effect.StateDrained, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationChange, Probe: effect.ProbeComponentConfigured, DesiredState: effect.StateConfigured, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationAdopt, Probe: effect.ProbeComponentServing, DesiredState: effect.StateServing, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationOffboard, Probe: effect.ProbeComponentInstalled, DesiredState: effect.StateAbsent, EffectClass: effect.EffectNonRetryable},
	}
}

func (a *Adapter) Install(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	action := a.action(adapter.OperationInstall)
	instance, err := a.instance(request)
	if err != nil {
		return adapter.Observation{}, err
	}

	unchanged, evidence, err := a.installed(ctx, instance, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationInstall, err)
	}
	observed := effect.StateUnchanged
	if !unchanged {
		if err := a.installDirectories(ctx, request, instance, target); err != nil {
			return adapter.Observation{}, err
		}
		observed = effect.StateInstalled
	}
	reading := observation(adapter.OperationInstall, action, observed)
	reading.EvidenceDigest = digest(append([]string{instance}, evidence...)...)
	return reading, nil
}

func (a *Adapter) Configure(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.writeConfiguration(ctx, request, target, adapter.OperationConfigure)
}

func (a *Adapter) Change(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.writeConfiguration(ctx, request, target, adapter.OperationChange)
}

func (a *Adapter) Adopt(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.Observe(ctx, request, target)
}

func (a *Adapter) Observe(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	action := a.action(adapter.OperationObserve)
	instance, err := a.instance(request)
	if err != nil {
		return adapter.Observation{}, err
	}
	configuration, err := a.configuration(ctx, instance, target)
	if err != nil {
		return adapter.Observation{}, a.refuse(request, adapter.OperationObserve, CodeNotInstalled, err.Error())
	}

	answering, evidence, err := a.serving(ctx, instance, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationObserve, err)
	}
	observed := effect.StateStopped
	if answering {
		observed = effect.StateServing
	}
	reading := observation(adapter.OperationObserve, action, observed)
	reading.EvidenceDigest = digest(instance, configuration.source, evidence)
	return reading, nil
}

func (a *Adapter) Drain(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	action := a.action(adapter.OperationDrain)
	instance, err := a.instance(request)
	if err != nil {
		return adapter.Observation{}, err
	}
	configuration, err := a.configuration(ctx, instance, target)
	if err != nil {
		return adapter.Observation{}, a.refuse(request, adapter.OperationDrain, CodeNotInstalled, err.Error())
	}

	self, err := a.self(ctx, instance, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationDrain, err)
	}
	remaining := configuration.others(self)
	majority := len(configuration.servers)/2 + 1
	before, err := a.answering(ctx, instance, remaining, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationDrain, err)
	}
	if len(before) < majority {
		return adapter.Observation{}, a.refuse(request, adapter.OperationDrain, CodeQuorumAtRisk,
			fmt.Sprintf("remaining=%d majority=%d", len(before), majority))
	}

	stopped, err := a.stop(ctx, instance, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationDrain, err)
	}
	admitting, err := a.waitNotAdmitting(ctx, instance, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationDrain, err)
	}
	if admitting {
		return adapter.Observation{}, a.refuse(request, adapter.OperationDrain, CodeStillAdmitting,
			configuration.address()+" stop="+strings.TrimSpace(stopped.Stdout)+" "+strings.TrimSpace(stopped.Stderr))
	}
	after, err := a.answering(ctx, instance, remaining, configuration, target)
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationDrain, err)
	}
	if len(after) < majority {
		return adapter.Observation{}, a.refuse(request, adapter.OperationDrain, CodeQuorumLost,
			fmt.Sprintf("remaining=%d majority=%d", len(after), majority))
	}

	reading := observation(adapter.OperationDrain, action, effect.StateDrained)
	reading.ExitStatus = int32(stopped.ExitCode)
	reading.Stdout = []byte(stopped.Stdout)
	reading.Stderr = []byte(stopped.Stderr)
	reading.EvidenceDigest = digest(instance, configuration.source, strings.Join(before, ","), strings.Join(after, ","), stopped.Stdout)
	return reading, nil
}

func (a *Adapter) Offboard(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	action := a.action(adapter.OperationOffboard)
	instance, err := a.instance(request)
	if err != nil {
		return adapter.Observation{}, err
	}
	configuration, err := a.configuration(ctx, instance, target)
	if err != nil {
		return adapter.Observation{}, a.refuse(request, adapter.OperationOffboard, CodeNotInstalled, err.Error())
	}
	if _, err := a.stop(ctx, instance, configuration, target); err != nil {
		return adapter.Observation{}, a.refusedTarget(request, adapter.OperationOffboard, err)
	}
	reading := observation(adapter.OperationOffboard, action, effect.StateAbsent)
	reading.EvidenceDigest = digest(instance, configuration.source)
	return reading, nil
}

func (a *Adapter) Action(ctx context.Context, request adapter.ActionRequest, target adapter.Target) (adapter.Observation, error) {
	declared, found := a.nativeAction(request.Action)
	if !found {
		return adapter.Observation{}, a.refuseAction(request, CodeActionUnknown, request.Action)
	}
	instance, err := a.instance(request.Request)
	if err != nil {
		return adapter.Observation{}, err
	}
	configuration, err := a.configuration(ctx, instance, target)
	if err != nil {
		return adapter.Observation{}, a.refuseAction(request, CodeNotInstalled, err.Error())
	}
	if configuration.port() != literalPort {
		return adapter.Observation{}, a.refuseAction(request, CodeActionPortNotLiteral, configuration.port())
	}

	if declared.Readback == nil || len(declared.Readback.Arguments) == 0 {
		return adapter.Observation{}, a.refuseAction(request, CodeReadbackUndeclared, declared.ID)
	}

	unit := effect.ActuatorActionUnitName(ID, declared.ID, instance)
	actuated, err := target.Run(ctx, entry.Systemctl(startVerb, unit).Argv(), nil)
	if err != nil {
		return adapter.Observation{}, a.refusedActionTarget(request, err)
	}
	actuatorState := effect.StateActive
	if actuated.ExitCode != 0 {
		actuatorState = effect.StateStopped
	}

	answer, err := target.Run(ctx, a.readback(declared, instance), nil)
	if err != nil {
		return adapter.Observation{}, a.refusedActionTarget(request, err)
	}
	observed := effect.StateInactive
	if quotaHolds(answer.Stdout+answer.Stderr, quotaOf(declared)) {
		observed = effect.StateActive
	}

	reading := adapter.Observation{
		Operation:      declared.ID,
		Probe:          effect.ProbeActuatorResult,
		ObservedState:  observed,
		Satisfies:      observed == effect.StateActive,
		ActuatorState:  actuatorState,
		CommandDigest:  digest(strings.Join(a.literalAction(declared, instance), " ")),
		EvidenceDigest: digest(instance, configuration.source, fmt.Sprint(actuated.ExitCode), answer.Stdout, answer.Stderr),
		ExitStatus:     int32(answer.ExitCode),
		Stdout:         []byte(answer.Stdout),
		Stderr:         []byte(answer.Stderr),
	}
	return reading, nil
}

func (a *Adapter) nativeAction(id string) (definition.Action, bool) {
	for _, action := range a.role.Actions {
		if action.ID == id {
			return action, true
		}
	}
	return definition.Action{}, false
}

func (a *Adapter) literalAction(action definition.Action, instance string) []string {
	line := []string{a.payloadRoot + "/" + action.Actuator.Executable}
	for _, argument := range action.Actuator.Arguments {
		line = append(line, strings.ReplaceAll(argument, definition.InstancePlaceholder, instance))
	}
	return line
}

func (a *Adapter) readback(action definition.Action, instance string) []string {
	line := []string{a.payloadRoot + "/" + action.Actuator.Executable}
	return append(line, action.Readback.ArgumentsFor(instance)...)
}

func quotaOf(action definition.Action) string {
	arguments := action.Actuator.Arguments
	for index, argument := range arguments {
		if argument == quotaFlag && index+1 < len(arguments) {
			return arguments[index+1]
		}
	}
	return ""
}

func quotaHolds(answer, count string) bool {
	for _, line := range strings.Split(answer, "\n") {
		position := strings.Index(line, quotaCountMark)
		if position < 0 {
			continue
		}
		held, _, _ := strings.Cut(line[position+len(quotaCountMark):], ",")
		if strings.TrimSpace(held) == count {
			return true
		}
	}
	return false
}

func (a *Adapter) refuseAction(request adapter.ActionRequest, code, detail string) *adapter.Refusal {
	return &adapter.Refusal{
		Code:       code,
		Definition: request.Service,
		Operation:  request.Action,
		Detail:     detail,
	}
}

func (a *Adapter) RecoveryPrerequisites(request adapter.Request) []adapter.Prerequisite {
	return []adapter.Prerequisite{
		{Code: "quorum_retained", Description: "the remaining voters answer the client protocol before the drained instance reports drained"},
		{Code: "data_directory_retained", Description: "the instance's data directory survives the loss of the Manager, so it rejoins with its own log"},
	}
}

type configuration struct {
	source   string
	settings map[string]string
	servers  []string
}

func (c configuration) port() string {
	return c.settings[clientPortKey]
}

func (c configuration) address() string {
	if address := c.settings[addressKey]; address != "" {
		return address
	}
	return probeAddress
}

func (c configuration) others(self string) []string {
	others := make([]string, 0, len(c.servers))
	for _, server := range c.servers {
		if server == self {
			continue
		}
		others = append(others, server)
	}
	return others
}

func (c configuration) hostOf(server string) string {
	host, _, _ := strings.Cut(server, ":")
	return host
}

func (a *Adapter) configuration(ctx context.Context, instance string, target adapter.Target) (configuration, error) {
	path := a.path(instance, a.configPath())
	result, err := target.Run(ctx, []string{catPath, path}, nil)
	if err != nil {
		return configuration{}, err
	}
	if result.ExitCode != 0 {
		return configuration{}, fmt.Errorf("cat %s: %s", path, strings.TrimSpace(result.Stderr))
	}
	parsed, err := parseConfiguration(result.Stdout)
	if err != nil {
		return configuration{}, err
	}
	return parsed, nil
}

func parseConfiguration(source string) (configuration, error) {
	parsed := configuration{source: source, settings: map[string]string{}, servers: []string{}}
	for _, line := range strings.Split(source, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		parsed.settings[name] = value
		if strings.HasPrefix(name, serverPrefix) {
			parsed.servers = append(parsed.servers, value)
		}
	}
	sort.Strings(parsed.servers)
	if parsed.port() == "" {
		return configuration{}, fmt.Errorf("zookeeper: the configuration declares no %s", clientPortKey)
	}
	return parsed, nil
}

func (a *Adapter) self(ctx context.Context, instance string, parsed configuration, target adapter.Target) (string, error) {
	dataDirectory := parsed.settings[dataDirectoryKey]
	if dataDirectory == "" {
		return "", fmt.Errorf("zookeeper: the configuration declares no %s", dataDirectoryKey)
	}
	result, err := target.Run(ctx, []string{catPath, strings.TrimSuffix(dataDirectory, "/") + "/" + myidFile}, nil)
	if err != nil || result.ExitCode != 0 {
		return "", fmt.Errorf("zookeeper: cannot read the instance id")
	}
	index, err := strconv.Atoi(strings.TrimSpace(result.Stdout))
	if err != nil || index < 1 || index > len(parsed.servers) {
		return "", fmt.Errorf("zookeeper: the instance id is outside the ensemble")
	}
	return parsed.servers[index-1], nil
}

func (a *Adapter) serving(ctx context.Context, instance string, parsed configuration, target adapter.Target) (bool, string, error) {
	result, err := a.srvr(ctx, instance, parsed.address(), parsed.port(), target)
	if err != nil {
		return false, "", err
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:"), result.Stdout, nil
}

func (a *Adapter) answering(ctx context.Context, instance string, servers []string, parsed configuration, target adapter.Target) ([]string, error) {
	answering := make([]string, 0, len(servers))
	for _, server := range servers {
		answers, err := a.answers(ctx, instance, parsed.hostOf(server), parsed.port(), target)
		if err != nil {
			return nil, err
		}
		if answers {
			answering = append(answering, server)
		}
	}
	return answering, nil
}

func (a *Adapter) answers(ctx context.Context, instance, address, port string, target adapter.Target) (bool, error) {
	result, err := a.srvr(ctx, instance, address, port, target)
	if err != nil {
		return false, err
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:"), nil
}

func (a *Adapter) srvr(ctx context.Context, instance, address, port string, target adapter.Target) (adapter.Result, error) {
	return target.Run(ctx, []string{ncPath, "-w", probeTimeout, address, port}, []byte("srvr"))
}

func (a *Adapter) waitNotAdmitting(ctx context.Context, instance string, parsed configuration, target adapter.Target) (bool, error) {
	deadline := time.Now().Add(stoppingBudget)
	for {
		admitting, err := a.answers(ctx, instance, parsed.address(), parsed.port(), target)
		if err != nil {
			return false, err
		}
		if !admitting {
			return false, nil
		}
		if time.Now().After(deadline) {
			return true, nil
		}
		time.Sleep(stoppingPoll)
	}
}

func (a *Adapter) stop(ctx context.Context, instance string, parsed configuration, target adapter.Target) (adapter.Result, error) {
	executable, arguments, err := a.componentCommand(instance)
	if err != nil {
		return adapter.Result{}, err
	}
	return target.Run(ctx, append([]string{executable}, append(arguments, stopVerb)...), nil)
}

func (a *Adapter) installed(ctx context.Context, instance string, target adapter.Target) (bool, []string, error) {
	executable, _, err := a.componentCommand(instance)
	if err != nil {
		return false, nil, err
	}
	result, err := target.Run(ctx, []string{testPath, "-x", executable}, nil)
	if err != nil {
		return false, nil, err
	}
	if result.ExitCode != 0 {
		return false, []string{executable}, nil
	}
	evidence := []string{executable}
	for _, directory := range a.role.Directories {
		observed, err := a.stat(ctx, instance, directory.Path, target)
		if err != nil {
			return false, evidence, err
		}
		evidence = append(evidence, directory.Path, observed.output)
		if !observed.match(directory) {
			return false, evidence, nil
		}
	}
	return true, evidence, nil
}

func (a *Adapter) installDirectories(ctx context.Context, request adapter.Request, instance string, target adapter.Target) error {
	for _, directory := range a.role.Directories {
		result, err := target.Run(ctx, []string{installPath, "-d", "-m", directory.Mode, "-o", directory.Owner, "-g", directory.Group, a.path(instance, directory.Path)}, nil)
		if err != nil {
			return a.refusedTarget(request, adapter.OperationInstall, err)
		}
		if result.ExitCode != 0 {
			return a.refuse(request, adapter.OperationInstall, CodeTargetRefused, strings.TrimSpace(result.Stderr))
		}
	}
	return nil
}

type modeOwnership struct {
	output string
}

func (a *Adapter) stat(ctx context.Context, instance, path string, target adapter.Target) (modeOwnership, error) {
	result, err := target.Run(ctx, []string{statPath, "-c", "%a %U %G", a.path(instance, path)}, nil)
	if err != nil {
		return modeOwnership{}, err
	}
	if result.ExitCode != 0 {
		return modeOwnership{}, nil
	}
	return modeOwnership{output: strings.TrimSpace(result.Stdout)}, nil
}

func (m modeOwnership) match(directory definition.Directory) bool {
	fields := strings.Fields(m.output)
	if len(fields) != 3 {
		return false
	}
	mode, err := strconv.ParseInt(strings.TrimLeft(directory.Mode, "0"), 8, 32)
	if err != nil {
		return false
	}
	observed, err := strconv.ParseInt(fields[0], 8, 32)
	if err != nil {
		return false
	}
	return observed == mode && fields[1] == directory.Owner && fields[2] == directory.Group
}

func (a *Adapter) writeConfiguration(ctx context.Context, request adapter.Request, target adapter.Target, operation adapter.Operation) (adapter.Observation, error) {
	action := a.action(operation)
	instance, err := a.instance(request)
	if err != nil {
		return adapter.Observation{}, err
	}
	file, found := a.configurationFile()
	if !found {
		return adapter.Observation{}, a.refuse(request, operation, CodeConfigurationGone, "configuration.files")
	}
	content := renderedConfiguration(request.Desired)
	result, err := target.Run(ctx, []string{installPath, "-m", file.Mode, "-o", file.Owner, "-g", file.Group, "/dev/stdin", a.path(instance, file.Path)}, []byte(content))
	if err != nil {
		return adapter.Observation{}, a.refusedTarget(request, operation, err)
	}
	if result.ExitCode != 0 {
		return adapter.Observation{}, a.refuse(request, operation, CodeTargetRefused, strings.TrimSpace(result.Stderr))
	}
	reading := observation(operation, action, effect.StateConfigured)
	reading.EvidenceDigest = digest(instance, content)
	return reading, nil
}

func renderedConfiguration(desired map[string]string) string {
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+desired[key])
	}
	return strings.Join(lines, "\n") + "\n"
}

func (a *Adapter) componentCommand(instance string) (string, []string, error) {
	unit, found := a.unit(instance)
	if !found {
		return "", nil, &adapter.Refusal{Code: CodeInstanceUnknown, Definition: ID, Field: "units", Detail: instance}
	}
	fields := strings.Fields(strings.ReplaceAll(unit.ExecStart, payloadPlaceholder, a.payloadRoot))
	if len(fields) == 0 {
		return "", nil, &adapter.Refusal{Code: CodeInstanceUnknown, Definition: ID, Field: "units", Detail: unit.Name}
	}
	arguments := make([]string, 0, len(fields)-1)
	for index, field := range fields[1:] {
		if index == len(fields)-2 {
			break
		}
		if field == a.configPath() || field == a.configDirectory() {
			field = a.path(instance, field)
		}
		arguments = append(arguments, field)
	}
	return fields[0], arguments, nil
}

func (a *Adapter) unit(instance string) (definition.Unit, bool) {
	for _, unit := range a.role.Units {
		name := strings.TrimSuffix(unit.Name, ".service")
		if strings.HasSuffix(name, "-"+instance) || strings.HasSuffix(name, "@"+instance) {
			return unit, true
		}
	}
	return definition.Unit{}, false
}

func (a *Adapter) configurationFile() (definition.ConfigurationFile, bool) {
	if len(a.role.Configuration.Files) == 0 {
		return definition.ConfigurationFile{}, false
	}
	return a.role.Configuration.Files[0], true
}

func (a *Adapter) configPath() string {
	file, found := a.configurationFile()
	if !found {
		return ""
	}
	return file.Path
}

func (a *Adapter) configDirectory() string {
	path := a.configPath()
	if path == "" {
		return ""
	}
	return strings.TrimSuffix(path, "/zoo.cfg")
}

func (a *Adapter) path(instance, path string) string {
	if a.root == "" {
		return path
	}
	return a.root + "/" + instance + path
}

func (a *Adapter) instance(request adapter.Request) (string, error) {
	switch a.role.Instances.Kind {
	case definition.InstancesFixed:
		for _, declared := range a.role.Instances.Values {
			if declared == request.Instance {
				return request.Instance, nil
			}
		}
	case definition.InstancesVariable:
		if effect.Literal(request.Instance) {
			return request.Instance, nil
		}
	}
	return "", &adapter.Refusal{
		Code:       CodeInstanceUnknown,
		Definition: request.Service,
		Operation:  string(request.Operation),
		Field:      "instances",
		Detail:     request.Instance,
	}
}

func (a *Adapter) action(operation adapter.Operation) adapter.Action {
	for _, declared := range a.Actions() {
		if declared.Operation == operation {
			return declared
		}
	}
	return adapter.Action{Operation: operation}
}

func (a *Adapter) refuse(request adapter.Request, operation adapter.Operation, code, detail string) *adapter.Refusal {
	return &adapter.Refusal{
		Code:       code,
		Definition: request.Service,
		Operation:  string(operation),
		Detail:     detail,
	}
}

func (a *Adapter) refusedTarget(request adapter.Request, operation adapter.Operation, err error) error {
	var policy *adapter.PolicyRefusal
	if errors.As(err, &policy) {
		return policy
	}
	return a.refuse(request, operation, CodeTargetRefused, err.Error())
}

func (a *Adapter) refusedActionTarget(request adapter.ActionRequest, err error) error {
	var policy *adapter.PolicyRefusal
	if errors.As(err, &policy) {
		return policy
	}
	return a.refuseAction(request, CodeTargetRefused, err.Error())
}

func observation(operation adapter.Operation, action adapter.Action, observed string) adapter.Observation {
	return adapter.Observation{
		Operation:     string(operation),
		Probe:         action.Probe,
		ObservedState: observed,
		Satisfies:     effect.Satisfies(action.Probe, action.DesiredState, observed),
	}
}

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}
