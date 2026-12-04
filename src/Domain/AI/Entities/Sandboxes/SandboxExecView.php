<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * One read of a command in the sandbox without following it
 * ({@see \DDD\Domain\AI\Services\Sandboxes\SandboxDetachableExecTransport::readExec()}): running, paused for the host
 * (with the drive requests it waits on) or finished (with its result). Over the direct transport a background job's
 * view is mapped onto the same form ({@see fromDirectJobView()}).
 *
 * The result carries the runner's exec result: `status` (OK, TIMED_OUT, KILLED, SHELL_EXITED, QUOTA_EXCEEDED,
 * MEMORY_EXCEEDED, FAILED), `exitCode`, `timedOut`, `durationMs`, `cwd`, `stdout` and `stderr` (`head`, `tail`,
 * `bytes`, `truncated`), `spillPath`.
 */
class SandboxExecView
{
    public const string STATE_RUNNING = 'running';
    public const string STATE_PAUSED = 'paused';
    public const string STATE_FINISHED = 'finished';

    /** @var string[] */
    public const array STATES = [self::STATE_RUNNING, self::STATE_PAUSED, self::STATE_FINISHED];

    /** @var string[] The exec result status of a direct job state ({@see \DDD\Domain\AI\Services\Sandboxes\Transports\SandboxServiceRunnerTransportService::JOB_STATES_BY_RESULT_STATUS} the other way) */
    public const array RESULT_STATUSES_BY_JOB_STATE = [
        'exited' => 'OK',
        'timedOut' => 'TIMED_OUT',
        'killed' => 'KILLED',
        'quotaExceeded' => 'QUOTA_EXCEEDED',
        'memoryExceeded' => 'MEMORY_EXCEEDED',
        'failed' => 'FAILED',
    ];

    public string $execId = '';

    /** @var string One of {@see STATES} */
    public string $state = self::STATE_RUNNING;

    public ?string $shellName = null;

    /** @var int|null Unix seconds of the start */
    public ?int $startedAt = null;

    /** @var SandboxExecDriveRequests The drive requests a paused command waits on */
    public SandboxExecDriveRequests $driveRequests;

    /** @var array<string, mixed>|null The exec result of a finished command */
    public ?array $result = null;

    public function __construct()
    {
        $this->driveRequests = new SandboxExecDriveRequests();
    }

    /**
     * @param array<string, mixed> $execView the service's `GET {url}/execs/{execId}` answer
     * @return static
     */
    public static function fromServiceExecView(array $execView): static
    {
        $sandboxExecView = new static();
        $sandboxExecView->execId = (string)($execView['execId'] ?? '');
        $state = (string)($execView['state'] ?? self::STATE_RUNNING);
        $sandboxExecView->result = is_array($execView['result'] ?? null) ? $execView['result'] : null;
        $sandboxExecView->state = in_array($state, static::STATES, true) ? $state : ($sandboxExecView->result !== null ? self::STATE_FINISHED : self::STATE_RUNNING);
        $sandboxExecView->shellName = is_string($execView['shell'] ?? null) && $execView['shell'] !== '' ? $execView['shell'] : null;
        $sandboxExecView->startedAt = static::parseUnixSeconds($execView['startedAt'] ?? null);
        $sandboxExecView->driveRequests = SandboxExecDriveRequests::fromWireRequests($execView['requests'] ?? []);
        return $sandboxExecView;
    }

    /**
     * @param array<string, mixed> $jobView the direct runner's job view (`{jobId, state, exitCode, timedOut, durationMs, stdout, stderr, spillPath?}`)
     * @param string $jobId
     * @return static
     */
    public static function fromDirectJobView(array $jobView, string $jobId): static
    {
        $sandboxExecView = new static();
        $sandboxExecView->execId = $jobId;
        $jobState = (string)($jobView['state'] ?? 'running');
        if ($jobState === 'running') {
            return $sandboxExecView;
        }
        $sandboxExecView->state = self::STATE_FINISHED;
        $result = $jobView;
        unset($result['jobId'], $result['state']);
        $result['status'] = static::RESULT_STATUSES_BY_JOB_STATE[$jobState] ?? 'FAILED';
        $sandboxExecView->result = $result;
        return $sandboxExecView;
    }

    public function isRunning(): bool
    {
        return $this->state === self::STATE_RUNNING;
    }

    public function isPaused(): bool
    {
        return $this->state === self::STATE_PAUSED;
    }

    public function isFinished(): bool
    {
        return $this->state === self::STATE_FINISHED;
    }

    /**
     * @return string|null the result status (OK, TIMED_OUT, KILLED, …); null while the command runs
     */
    public function findResultStatus(): ?string
    {
        return $this->result === null ? null : (string)($this->result['status'] ?? 'OK');
    }

    /**
     * @return int|null the exit code of a finished command
     */
    public function findExitCode(): ?int
    {
        $exitCode = $this->result['exitCode'] ?? null;
        return is_numeric($exitCode) ? (int)$exitCode : null;
    }

    /**
     * @param mixed $moment RFC 3339 text or unix seconds
     * @return int|null
     */
    protected static function parseUnixSeconds(mixed $moment): ?int
    {
        if (is_int($moment) || (is_string($moment) && ctype_digit($moment))) {
            return (int)$moment;
        }
        if (!is_string($moment) || $moment === '') {
            return null;
        }
        $timestamp = strtotime($moment);
        return $timestamp === false ? null : $timestamp;
    }
}
