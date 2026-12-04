<?php

declare(strict_types=1);

/**
 * Agent sandbox module: the `shell` tool of the agent (`Agent.Sandbox.Shell`).
 *
 * How long a command runs in the foreground before it goes on in the background is ddd-agents'
 * `AI.backgroundJobs.detachWindowSeconds` (30); a command with `background: true` is followed only
 * `backgroundStartWindowSeconds`. Both apply where commands can be detached (transport `service`, a root conversation,
 * admitted by the core); elsewhere the tool works as before (foreground limits, background jobs read with jobId).
 *
 * A config file replaces the module's default file as a whole: keep every key.
 */
return [
    // seconds a command started with background: true is followed before it is answered as running in the background
    // (service transport); over the direct transport the seconds before its job is read once
    'backgroundStartWindowSeconds' => 5,
];
