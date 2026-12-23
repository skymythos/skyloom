package acpdriver

func (d *Driver) ownerAccess() ownerAccess {
	return ownerAccess{Gateway: d.config.SessionGateway, NativeCommands: d.config.NativeCommands, Bridge: d.config.AgentBridge, PersonalCLI: d.config.TaskCLI != nil}
}
func (d *Driver) nativeControlEnvironment(runtimeID string, environment []string) []string {
	return d.ownerAccess().Environment(runtimeID, environment)
}
