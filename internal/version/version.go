// Package version хранит версии компонентов Project Manager.
// Поднимать при каждом релизе соответствующего компонента.
package version

var (
	// Server — версия сервера (служба project-manager.exe).
	Server = "1.0.2"

	// Agent — версия агента (pm-agent.exe / ProjectManager-Agent-Setup.exe).
	Agent = "1.0.0"

	// Tray — версия трея (project-manager-tray.exe).
	Tray = "1.0.0"
)
