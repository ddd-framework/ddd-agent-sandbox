<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Exceptions\Sandboxes;

use DDD\Infrastructure\Exceptions\InternalErrorException;

/**
 * A call to a sandbox runner that did not get the answer it needs: the runner's status and error code (runner/README.md of
 * this package: `{"error": "<CODE>", "message": "…"}`), or status 0 when no runner answered. The
 * runner's messages never carry commands, output or file names, so the message is safe to log.
 */
class SandboxRunnerException extends InternalErrorException
{
    /** @var string The runner holds another session (503, a claim tries the next pod) */
    public const string RUNNER_BUSY = 'RUNNER_BUSY';

    /** @var string The session ended on the runner (released, idle, pod restarted): claim again and restore */
    public const string SESSION_NOT_FOUND = 'SESSION_NOT_FOUND';

    /** @var string The path names no file of the workspace */
    public const string FILE_NOT_FOUND = 'FILE_NOT_FOUND';

    /** @var string The runner's drive cache holds no blob of that sha256 (any more) */
    public const string BLOB_NOT_FOUND = 'BLOB_NOT_FOUND';

    /** @var string A command already runs in this shell */
    public const string SHELL_BUSY = 'SHELL_BUSY';

    /** @var string No connection to the runner (refused, connect timeout, no address): the request never reached it */
    public const string UNREACHABLE = 'UNREACHABLE';

    /** @var string The connection was open, but no answer came (read timeout, reset): the runner may have acted on it */
    public const string NO_ANSWER = 'NO_ANSWER';

    /** @var string The workspace would pass its disk quota (PUT 413; an exec answers it as its status) */
    public const string QUOTA_EXCEEDED = 'QUOTA_EXCEEDED';

    /** @var string Service: no idle runner pod in the pool within the create call's wait (503, `Retry-After`) */
    public const string CAPACITY_EXHAUSTED = 'CAPACITY_EXHAUSTED';

    /** @var string Service: the tenant holds as many live sandboxes as its quota allows (429) */
    public const string TENANT_QUOTA_EXCEEDED = 'TENANT_QUOTA_EXCEEDED';

    /** @var string Service: too many calls of this key or sandbox (429, `Retry-After`) */
    public const string RATE_LIMITED = 'RATE_LIMITED';

    /** @var string Service: the sandbox was released, expired or its pod was lost (410): create again and restore */
    public const string SANDBOX_GONE = 'SANDBOX_GONE';

    /** @var string Service: no such sandbox of this tenant (404): create again and restore */
    public const string SANDBOX_NOT_FOUND = 'SANDBOX_NOT_FOUND';

    /** @var string Service: the sandbox token expired (401): refresh it with the API key and repeat */
    public const string TOKEN_EXPIRED = 'TOKEN_EXPIRED';

    /** @var string Service: the sandbox token does not verify or its generation was revoked (401); refreshed once (a
     * signing key rotated away), a second refusal is thrown */
    public const string TOKEN_INVALID = 'TOKEN_INVALID';

    /** @var string Service: no or unknown API key (401) */
    public const string UNAUTHENTICATED = 'UNAUTHENTICATED';

    /** @var string Service: the edge sent nothing to the runner (dial error, no runner; 503): safe to repeat */
    public const string UNAVAILABLE = 'UNAVAILABLE';

    /** @var string Service: the edge's call to the runner was under way and its outcome is open (502): the runner may
     * have acted on it; a start (`clientExecId`) or a `continue` is repeated, nothing else */
    public const string UPSTREAM_UNCLEAR = 'UPSTREAM_UNCLEAR';

    /** @var string Service: the sandbox's restore has not ended yet (409): an exec or drive call waits for it */
    public const string NOT_RESTORED = 'NOT_RESTORED';

    /** @var string Service: no exec (command) of that id in the sandbox (404) */
    public const string EXEC_NOT_FOUND = 'EXEC_NOT_FOUND';

    /** @var string Direct: no background job of that id in the session (404); the service's EXEC_NOT_FOUND of a job read is answered as this */
    public const string JOB_NOT_FOUND = 'JOB_NOT_FOUND';

    /** @var string[] The codes that say the session or sandbox ended on the runner side: claim (create) again and restore */
    public const array ENDED_SESSION_CODES = [self::SESSION_NOT_FOUND, self::SANDBOX_GONE, self::SANDBOX_NOT_FOUND];

    /** @var string[] Service: the codes of a create that found no room: release the own idle sandboxes once, then retry */
    public const array NO_CAPACITY_CODES = [self::CAPACITY_EXHAUSTED, self::TENANT_QUOTA_EXCEEDED];

    public int $runnerStatusCode = 0;

    /** @var array<string, mixed> The runner's error answer as decoded (e.g. totalBytes and limitBytes of QUOTA_EXCEEDED) */
    public array $runnerErrorBody = [];

    public string $runnerErrorCode = self::UNREACHABLE;

    /**
     * @param int $runnerStatusCode
     * @param string $runnerErrorCode
     * @param string $message
     * @param array<string, mixed> $runnerErrorBody
     * @return static
     */
    public static function fromRunner(int $runnerStatusCode, string $runnerErrorCode, string $message, array $runnerErrorBody = []): static
    {
        $sandboxRunnerException = new static("Sandbox runner answered {$runnerStatusCode} {$runnerErrorCode}: {$message}");
        $sandboxRunnerException->runnerStatusCode = $runnerStatusCode;
        $sandboxRunnerException->runnerErrorCode = $runnerErrorCode;
        $sandboxRunnerException->runnerErrorBody = $runnerErrorBody;
        return $sandboxRunnerException;
    }

    /**
     * @return bool Whether the session is gone on its runner (claim again, restore, retry): it ended (SESSION_NOT_FOUND;
     *     service: SANDBOX_GONE, SANDBOX_NOT_FOUND) or nothing takes the connection (UNREACHABLE)
     */
    public function isSessionGone(): bool
    {
        return $this->hasSessionEnded() || $this->runnerErrorCode === static::UNREACHABLE;
    }

    /**
     * @return bool Whether the runner side says the session (sandbox) ended: released, expired, pod lost
     */
    public function hasSessionEnded(): bool
    {
        return in_array($this->runnerErrorCode, static::ENDED_SESSION_CODES, true);
    }

    /**
     * @return bool Service: whether a create found no room (capacity of the pool or the tenant's quota)
     */
    public function isNoCapacity(): bool
    {
        return in_array($this->runnerErrorCode, static::NO_CAPACITY_CODES, true);
    }
}
