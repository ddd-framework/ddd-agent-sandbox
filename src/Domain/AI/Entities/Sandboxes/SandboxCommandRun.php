<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * One command run in a conversation's shell: the runner's exec answer (foreground: status, exitCode, stdout, stderr,
 * cwd, …; background: jobId, state — the raw answer of the runner contract, runner/README.md), what the save that
 * followed changed (null for a background command), and how long the runner took.
 *
 * A command started by {@see \DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService::runShellCommandDetachable()}
 * that still runs after its window carries its mark ({@see $detachedExec}) and what it printed so far; it was not
 * saved and its cwd was not taken over.
 */
class SandboxCommandRun
{
    /** @var array<string, mixed> the runner's exec answer as it came */
    public array $execAnswer = [];

    public ?SandboxWorkspaceSyncResult $syncResult = null;

    public int $runnerMilliseconds = 0;

    /** @var string|null The shell the command ran in */
    public ?string $shellName = null;

    /** @var string[] The shells tried first that were busy (the command moved on to {@see $shellName}) */
    public array $busyShellNames = [];

    /** @var SandboxDetachedExec|null The mark of a command that still runs after its window; null when it ended */
    public ?SandboxDetachedExec $detachedExec = null;

    /** @var string|null The end of what a detached command printed within its window */
    public ?string $outputSoFar = null;

    /**
     * @return bool whether the command still runs in the background (it was detached after its window)
     */
    public function isDetached(): bool
    {
        return $this->detachedExec !== null;
    }
}
