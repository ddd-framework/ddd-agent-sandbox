<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCommandRun;
use DDD\Domain\AI\Entities\Sandboxes\SandboxJobRead;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;

/**
 * A workspaces service whose runner answers are scripted: the shell tool runs its own code over them, so a test reads
 * the answer the tool really writes. Nothing is claimed, saved or noted.
 */
class ScriptedSandboxWorkspacesService extends TestableSandboxWorkspacesService
{
    /** @var SandboxCommandRun|null The answer of the next command */
    public ?SandboxCommandRun $scriptedCommandRun = null;

    /** @var SandboxJobRead|null The answer of the next read of a background job */
    public ?SandboxJobRead $scriptedJobRead = null;

    /** @var string|null The workspace note of the first answer of a conversation */
    public ?string $scriptedStateNote = null;

    /** @var string[] The notes a call takes for its conversation */
    public array $scriptedPendingNotes = [];

    /** @var bool Whether the call restarted the session */
    public bool $scriptedSessionRestart = false;

    /** @var SandboxSession|null The session the cache holds for every workspace; null = none */
    public ?SandboxSession $scriptedSession = null;

    public function findSession(string $workspaceKey): ?SandboxSession
    {
        return $this->scriptedSession;
    }

    public function startCallTimings(): void
    {
        $this->callTimings = [];
        $this->lastCallRestartedSession = $this->scriptedSessionRestart;
    }

    public function runShellCommand(string $workspaceKey, string $conversationKey, string $command, int $timeoutSeconds, bool $background): SandboxCommandRun
    {
        return $this->scriptedCommandRun ?? new SandboxCommandRun();
    }

    public function readBackgroundJob(string $workspaceKey, string $jobId, bool $kill): SandboxJobRead
    {
        return $this->scriptedJobRead ?? new SandboxJobRead();
    }

    public function buildCommandHintLines(string $workspaceKey, array $execAnswer): array
    {
        return [];
    }

    public function noteActivity(string $workspaceKey, string $conversationKey, array $readPaths = []): void
    {
    }

    public function buildStateNoteOnce(string $workspaceKey, string $conversationKey, ?string $ownerDescription = null): ?string
    {
        return $this->scriptedStateNote;
    }

    public function takePendingNotes(string $workspaceKey, string $conversationKey): array
    {
        return $this->scriptedPendingNotes;
    }
}
