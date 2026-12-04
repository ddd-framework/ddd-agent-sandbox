<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxExecWindowResult;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use Symfony\Component\DependencyInjection\Attribute\Exclude;

/**
 * The `continue` a live store calls while it answers the drive pauses of a command within its detach window
 * ({@see SandboxLiveWorkspaceStore::answerPausedCommand()}): each round is followed only for what is left of the
 * window, and the last window result is kept for the caller ({@see $lastWindowResult}). One object per paused command;
 * no service.
 *
 * @phpstan-consistent-constructor
 */
#[Exclude]
class SandboxExecWindowContinuation
{
    public SandboxDetachableExecTransport $sandboxDetachableExecTransport;

    public SandboxRunnerHandle $sandboxRunnerHandle;

    /** @var int The runner's limit of the command */
    public int $timeoutSeconds = 0;

    /** @var float Clock seconds (`microtime(true)`) at which the window ends */
    public float $windowEndsAt = 0.0;

    /** @var SandboxExecWindowResult The answer of the last round (at first the paused result the rounds start from) */
    public SandboxExecWindowResult $lastWindowResult;

    public static function create(
        SandboxDetachableExecTransport $sandboxDetachableExecTransport,
        SandboxRunnerHandle $sandboxRunnerHandle,
        int $timeoutSeconds,
        float $windowEndsAt,
        SandboxExecWindowResult $pausedWindowResult
    ): static {
        $sandboxExecWindowContinuation = new static();
        $sandboxExecWindowContinuation->sandboxDetachableExecTransport = $sandboxDetachableExecTransport;
        $sandboxExecWindowContinuation->sandboxRunnerHandle = $sandboxRunnerHandle;
        $sandboxExecWindowContinuation->timeoutSeconds = $timeoutSeconds;
        $sandboxExecWindowContinuation->windowEndsAt = $windowEndsAt;
        $sandboxExecWindowContinuation->lastWindowResult = $pausedWindowResult;
        return $sandboxExecWindowContinuation;
    }

    /**
     * Posts the answers of one round and follows the command for the rest of the window.
     *
     * @param int|string $execReference the exec id
     * @param array<int, array<string, mixed>> $responses the store's answers (`{requestId, ok, message}`, the runner's wire form)
     * @return array<string, mixed> the next answer of the store's loop ({@see SandboxExecWindowResult::toLoopAnswer()})
     * @throws SandboxRunnerException
     */
    public function continueExec(int|string $execReference, array $responses): array
    {
        $this->lastWindowResult = $this->sandboxDetachableExecTransport->continueExecWithinWindow(
            $this->sandboxRunnerHandle,
            (string)$execReference,
            $responses,
            $this->timeoutSeconds,
            max(0, (int)ceil($this->windowEndsAt - microtime(true)))
        );
        return $this->lastWindowResult->toLoopAnswer();
    }
}
