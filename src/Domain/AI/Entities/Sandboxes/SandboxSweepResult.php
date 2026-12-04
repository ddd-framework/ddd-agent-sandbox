<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/** What one sweep of the worker loop did: workspaces whose overdue unsaved change it saved, sessions it released */
class SandboxSweepResult
{
    /** @var string[] */
    public array $flushedWorkspaceKeys = [];

    /** @var string[] */
    public array $releasedWorkspaceKeys = [];

    /** @var string[] one line per workspace that could not be saved (`<workspace key>: <reason>`); kept for the next sweep */
    public array $failedLines = [];
}
