<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxExecView;
use DDD\Domain\AI\Entities\Sandboxes\SandboxExecWindowResult;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;

/**
 * A transport that can let go of a running foreground command and read it later without following it: the start
 * follows at most a window, a command that still runs after it is left untouched in the sandbox, and a later read of
 * it (from any process) shows `paused` as `paused`. Only the service transport serves it
 * ({@see \DDD\Domain\AI\Services\Sandboxes\Transports\SandboxServiceRunnerTransportService}); the runner does not
 * change: it keeps every exec until it ends.
 */
interface SandboxDetachableExecTransport
{
    /**
     * Starts a foreground exec (`POST /execs` with a `clientExecId`) and follows it at most `$windowSeconds`.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $command
     * @param string $shellName
     * @param string|null $cwd
     * @param int $timeoutSeconds the runner's limit of the command (it may run on after the window up to it)
     * @param int $windowSeconds
     * @param callable(string, string): void|null $outputListener
     * @return SandboxExecWindowResult
     * @throws SandboxRunnerException
     */
    public function executeWithinWindow(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, int $windowSeconds, ?callable $outputListener = null): SandboxExecWindowResult;

    /**
     * Answers a drive pause (`continue`) and follows on, at most `$windowSeconds`; with 0 it answers and does not
     * follow (a still-running result).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @param array<int, array<string, mixed>> $responses one response per drive request ({requestId, ok, message?, …})
     * @param int $timeoutSeconds
     * @param int $windowSeconds
     * @param callable(string, string): void|null $outputListener
     * @return SandboxExecWindowResult
     * @throws SandboxRunnerException
     */
    public function continueExecWithinWindow(SandboxRunnerHandle $runnerHandle, string $execId, array $responses, int $timeoutSeconds, int $windowSeconds, ?callable $outputListener = null): SandboxExecWindowResult;

    /**
     * `GET /execs/{execId}`, without hiding `paused`.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @return SandboxExecView
     * @throws SandboxRunnerException EXEC_NOT_FOUND for an exec the runner does not keep; SANDBOX_GONE for an ended sandbox
     */
    public function readExec(SandboxRunnerHandle $runnerHandle, string $execId): SandboxExecView;

    /**
     * `POST /execs/{execId}/kill {"signal":"KILL"}`; an exec the runner does not keep is no error.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @return void
     * @throws SandboxRunnerException
     */
    public function killExec(SandboxRunnerHandle $runnerHandle, string $execId): void;
}
