# Knowledge check 0.8.16

Version: 0.8.16
Since: v0.8.15

## Changelog entries

- **Fixed: a file of a connected drive gets the route into the own drive** — the module skill
  (`ddd-module-agent-sandbox-specialist`, the drive store and the file tools), the agent skills Agent.Sandbox.Shell and
  Agent.Sandbox.Pptx. The agents side (pictures of a connected drive in `viewImages`, the copyFiles hint) is in
  ddd-agents 0.30.0; this release also moves the ddd-agents conflict to `>=0.31.0` (release step).

## New symbols

- `SandboxWorkspaceZones::CONNECTED_DRIVE_REFERENCE_PATTERN`, `SandboxWorkspaceZones::findConnectedDriveReference()`,
  `SandboxWorkspaceZones::buildConnectedDriveRouteText()`.
- `SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine()`.

## Knowledge pass (a fresh session, not the one that built the change)

Pending.
