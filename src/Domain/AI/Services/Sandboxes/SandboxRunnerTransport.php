<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryListing;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDiskUsage;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerExecRecord;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerProcess;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerSessionEvent;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;

/**
 * Port: how the calls of one sandbox session reach its runner. Two implementations, chosen per session by the
 * handle's transport ({@see SandboxRunnerHandle::$transport}):
 *
 * - `direct` ({@see Transports\SandboxDirectRunnerTransportService}): the runner pods themselves, the 0.6 contract
 *   (`/v1/sessions/{id}/…`), one blocking call per command;
 * - `service` ({@see Transports\SandboxServiceRunnerTransportService}): the sandbox service API v1, control plane with
 *   the API key, data plane with the sandbox token; a command is started and its events are followed with a cursor.
 *
 * Both answer the same shapes (the runner's exec result, job view, manifest, …), so the workspace service and the
 * stores do not know which transport serves a session. Every refusal is a {@see SandboxRunnerException} with the
 * runner's or the service's status and error code (status 0: no answer).
 */
interface SandboxRunnerTransport
{
    /**
     * @return string {@see SandboxRunnerHandle::TRANSPORT_DIRECT} or {@see SandboxRunnerHandle::TRANSPORT_SERVICE}
     */
    public function getTransportName(): string;

    /**
     * One drive call of a session in drive mode: status, stage, upload, commit, pull, materialize, merge, resolve, pin.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $method GET or POST
     * @param string $driveCall
     * @param array<string, mixed>|null $body
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function callDrive(SandboxRunnerHandle $runnerHandle, string $method, string $driveCall, ?array $body = null): array;

    /**
     * Runs a command. Foreground: the exec result once the command ended, or `{status: DRIVE_REQUESTS, seq|execId,
     * driveRequests}` while the in-session `drive` CLI waits for the host. Background: `{jobId, state: running}`.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $command
     * @param string $shellName
     * @param string|null $cwd relative to /workspace or absolute
     * @param int $timeoutSeconds
     * @param bool $background
     * @param callable(string, string): void|null $outputListener called with (stream, text) as output arrives
     *     (service only; `direct` has no live output)
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array;

    /**
     * Answers the drive requests of a paused foreground command; the exec result (final, or DRIVE_REQUESTS again).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param int|string $execReference `seq` (direct) or `execId` (service) of the paused command's answer
     * @param array<int, array<string, mixed>> $responses
     * @param int $timeoutSeconds the command's timeout
     * @param callable(string, string): void|null $outputListener
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function continueExec(SandboxRunnerHandle $runnerHandle, int|string $execReference, array $responses, int $timeoutSeconds, ?callable $outputListener = null): array;

    /**
     * The view of a background job, or kills it first.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $jobId
     * @param bool $kill
     * @return array<string, mixed> `{jobId, state: running|exited|timedOut|killed|quotaExceeded|memoryExceeded, exitCode, …}`
     * @throws SandboxRunnerException JOB_NOT_FOUND
     */
    public function readJob(SandboxRunnerHandle $runnerHandle, string $jobId, bool $kill): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @param int $timeoutSeconds
     * @return string
     * @throws SandboxRunnerException FILE_NOT_FOUND
     */
    public function readFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, int $timeoutSeconds): string;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $sha256
     * @param int $timeoutSeconds
     * @return string
     * @throws SandboxRunnerException BLOB_NOT_FOUND
     */
    public function readDriveBlobBytes(SandboxRunnerHandle $runnerHandle, string $sha256, int $timeoutSeconds): string;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @param string $bytes
     * @param string|null $mode
     * @param string|null $mtime
     * @return array{path: string, size: int, sha256: string}
     * @throws SandboxRunnerException
     */
    public function writeFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, string $bytes, ?string $mode = null, ?string $mtime = null): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function readManifest(SandboxRunnerHandle $runnerHandle): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return array{released: bool, durationMs?: int}
     * @throws SandboxRunnerException
     */
    public function releaseSession(SandboxRunnerHandle $runnerHandle): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return SandboxRunnerProcess[]
     * @throws SandboxRunnerException
     */
    public function findProcesses(SandboxRunnerHandle $runnerHandle): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param int $limit
     * @return SandboxRunnerExecRecord[]
     * @throws SandboxRunnerException
     */
    public function findRecentExecs(SandboxRunnerHandle $runnerHandle, int $limit): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param int $limit
     * @return SandboxRunnerSessionEvent[]
     * @throws SandboxRunnerException
     */
    public function findSessionEvents(SandboxRunnerHandle $runnerHandle, int $limit): array;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return SandboxRunnerDiskUsage
     * @throws SandboxRunnerException
     */
    public function readDiskUsage(SandboxRunnerHandle $runnerHandle): SandboxRunnerDiskUsage;

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @return SandboxRunnerDirectoryListing
     * @throws SandboxRunnerException
     */
    public function listDirectory(SandboxRunnerHandle $runnerHandle, string $relativePath): SandboxRunnerDirectoryListing;
}
