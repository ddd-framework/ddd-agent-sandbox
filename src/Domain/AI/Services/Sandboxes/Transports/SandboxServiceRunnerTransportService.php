<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryListing;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDiskUsage;
use DDD\Domain\AI\Entities\Sandboxes\SandboxExecView;
use DDD\Domain\AI\Entities\Sandboxes\SandboxExecWindowResult;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerClaim;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerPool;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceSettings;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\SandboxDetachableExecTransport;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerTransport;
use DDD\Infrastructure\Libs\Config;
use GuzzleHttp\Client;
use GuzzleHttp\Psr7\Utils;
use GuzzleHttp\RequestOptions;
use Psr\Http\Message\ResponseInterface;
use RuntimeException;
use Throwable;

/**
 * Transport `service`: the sandbox service API v1 (`SandboxServiceContract`). The application holds an API key for the
 * control plane (`X-API-Key`: create, list, release, token, inspect reads) and per sandbox the data-plane `url` and a
 * short-lived token (`Authorization: Bearer`: restore, execs and their events, files, manifest, drive). Headers of a
 * gateway in front (`extraHeaders`) go with every call.
 *
 * "Not sent" is only UNREACHABLE (our own connection never opened) and the edge's `503 UNAVAILABLE`; every other failure
 * (NO_ANSWER, `502 UPSTREAM_UNCLEAR`, a gateway's 502/503/504) may have reached the runner. Redirects are never
 * followed. Retries live here where they are safe and local:
 * - a token that expires within {@see TOKEN_REFRESH_MARGIN_SECONDS} is refreshed before the call; an answer
 *   TOKEN_EXPIRED or TOKEN_INVALID refreshes once and repeats the call (a second refusal is thrown);
 * - `429 RATE_LIMITED` (the edge refuses before forwarding) is waited for (`retryAfterSeconds`) and repeated, up to
 *   {@see RATE_LIMIT_MAX_WAIT_SECONDS} in all;
 * - a control call that never connected (UNREACHABLE) is repeated once;
 * - the restore right after a create (the first call that reaches a fresh pod through the edge) is repeated with a
 *   growing pause while nothing was sent ({@see FRESH_POD_RETRY_PAUSES_MILLISECONDS}); an unclear restore reads the
 *   sandbox's `restoreState` instead of releasing it;
 * - a command start carries a random `clientExecId` (the runner starts it once) and is repeated, like a `continue`
 *   (the runner answers an answered request again with 202), over the outage window of the follow;
 * - following a command's events survives cut connections, heartbeats and gaps: the cursor (`after`) resumes where the
 *   last call stopped; reading the end result runs under the same handling.
 * Everything else (create again after SANDBOX_GONE, release the own idle sandboxes after CAPACITY_EXHAUSTED) is the
 * workspace service's decision: it gets the refusal as a {@see SandboxRunnerException}.
 *
 * A command is started with `waitSeconds` (a short one comes back finished in the same call) and its events are
 * followed until `exit`. A `request` event (the in-session `drive` CLI waits for the host) is answered as
 * `{status: DRIVE_REQUESTS, execId, driveRequests}` — the shape the drive store's loop answers; `continueExec()` posts
 * the answers and follows on from the same cursor.
 *
 * Detaching ({@see SandboxDetachableExecTransport}): a foreground command may be followed for a window only
 * ({@see executeWithinWindow()}, {@see continueExecWithinWindow()}); one that still runs after it stays untouched in the
 * sandbox and is read later by {@see readExec()} (`paused` stays `paused`) or ended by {@see killExec()}.
 */
class SandboxServiceRunnerTransportService extends SandboxHttpTransportService implements SandboxRunnerTransport, SandboxDetachableExecTransport
{
    /** @var string The restore of a sandbox someone restored already (409): attach instead */
    public const string ALREADY_RESTORED = 'ALREADY_RESTORED';

    /** @var int A token closer than this to its expiry is refreshed before a call */
    public const int TOKEN_REFRESH_MARGIN_SECONDS = 60;

    /** @var int[] Pauses before the repeats of the restore after a create while the edge reaches no runner yet */
    public const array FRESH_POD_RETRY_PAUSES_MILLISECONDS = [250, 500, 1000, 2000];

    /** @var string[] Codes that say a data call was never sent to the runner (safe to repeat): our own connection never
     * opened, or the edge says it sent nothing. A gateway's 502/503 without the edge's code is no such proof */
    public const array NOT_FORWARDED_CODES = [SandboxRunnerException::UNREACHABLE, SandboxRunnerException::UNAVAILABLE];

    /** @var string[] Codes of a call whose outcome is open or that was not sent: an events or result read is asked
     * again, a start (by its `clientExecId`) and a `continue` are repeated (the runner applies each once) */
    public const array FOLLOW_RETRY_CODES = [
        SandboxRunnerException::UNREACHABLE,
        SandboxRunnerException::NO_ANSWER,
        SandboxRunnerException::UNAVAILABLE,
        SandboxRunnerException::UPSTREAM_UNCLEAR,
        'HTTP_502',
        'HTTP_503',
        'HTTP_504',
    ];

    /** @var string[] Codes of a restore whose outcome is open: the sandbox's `restoreState` decides, never a release */
    public const array UNCLEAR_RESTORE_CODES = [SandboxRunnerException::NO_ANSWER, SandboxRunnerException::UPSTREAM_UNCLEAR, 'HTTP_502', 'HTTP_503', 'HTTP_504'];

    /** @var string `restoreState` of a sandbox: no restore began */
    public const string RESTORE_STATE_NONE = 'none';

    /** @var string `restoreState`: a restore runs */
    public const string RESTORE_STATE_RUNNING = 'running';

    /** @var string `restoreState`: the restore ended successfully */
    public const string RESTORE_STATE_DONE = 'done';

    /** @var string[] */
    public const array RESTORE_STATES = [self::RESTORE_STATE_NONE, self::RESTORE_STATE_RUNNING, self::RESTORE_STATE_DONE];

    /** @var int Seconds a claim waits for another process's restore (`running`) before it gives up */
    public const int RESTORE_WAIT_SECONDS = 60;

    /** @var int The pause (ms) between two reads of a running restore */
    public const int RESTORE_WAIT_POLL_MILLISECONDS = 1000;

    /** @var int Restores of one claim whose outcome stayed open before the claim gives up (nothing is released) */
    public const int MAX_UNCLEAR_RESTORES = 3;

    /** @var int Seconds one data call may wait in all for `429 RATE_LIMITED` before the refusal is thrown */
    public const int RATE_LIMIT_MAX_WAIT_SECONDS = 60;

    /** @var int The pause (ms) between two events calls that do not block on the service (`waitSeconds` 0) */
    public const int NON_BLOCKING_POLL_PAUSE_MILLISECONDS = 1000;

    /** @var int Execs whose cursor or answered requests this process keeps (paused, given up by their caller) */
    public const int MAX_KEPT_EXEC_STATES = 100;

    /** @var int Event calls in a row that bring nothing (no line, no heartbeat) before the follow may give up */
    public const int MAX_FOLLOW_FAILURES_IN_A_ROW = 5;

    /** @var int Seconds the events may stay unreachable before the follow gives up (beside the failures in a row): a
     * restart or replacement of the service (one broker pod: the new pod is up after some seconds) must not lose a
     * command that keeps running on the runner */
    public const int FOLLOW_OUTAGE_SECONDS = 60;

    /** @var int Seconds an events call may take beyond its `waitSeconds` */
    public const int EVENTS_CALL_MARGIN_SECONDS = 15;

    /** @var int The pause (ms) of the first repeat of a failed events call; doubles up to 4 s */
    public const int FOLLOW_RETRY_PAUSE_MILLISECONDS = 250;

    /** @var int Seconds of the restore call (inline files up to 64 MiB, or the drive block with its downloads) */
    public const int RESTORE_CALL_TIMEOUT_SECONDS = 180;

    /** @var string[] The job states of the runner's job view, by the exec result's status */
    public const array JOB_STATES_BY_RESULT_STATUS = [
        'OK' => 'exited',
        'SHELL_EXITED' => 'exited',
        'TIMED_OUT' => 'timedOut',
        'KILLED' => 'killed',
        'QUOTA_EXCEEDED' => 'quotaExceeded',
        'MEMORY_EXCEEDED' => 'memoryExceeded',
        'FAILED' => 'failed',
    ];

    /** @var string[] The states a runner job view carries */
    public const array JOB_STATES = ['running', 'exited', 'timedOut', 'killed', 'quotaExceeded', 'memoryExceeded', 'failed'];

    protected ?Client $httpClient = null;

    protected ?SandboxServiceSettings $sandboxServiceSettings = null;

    /** @var int[] The event cursor of a command paused on a request, by exec id (continueExec follows on from it) */
    protected array $eventCursorsByExecId = [];

    /** @var array<string, array<string, true>> The request ids answered by `continue`, by exec id: a request event of
     * those is not handed out again when a follow starts before it (no cursor kept, a paused start answer) */
    protected array $answeredRequestIdsByExecId = [];

    public function getTransportName(): string
    {
        return SandboxRunnerHandle::TRANSPORT_SERVICE;
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Control plane
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * Creates a sandbox for the workspace and restores it: `POST /v1/sandboxes`, then `POST {url}/restore` with the
     * inline files or the drive block.
     *
     * A sandbox of the key that lives already (`created: false`: the workspace of an agent space is shared by its
     * conversations and processes, another one may be working in it right now) is never released for an own failure
     * ({@see SandboxRunnerClaim::$isSelfCreated} false). Its `restoreState` decides: `done` attaches
     * ({@see SandboxRunnerClaim::$isAttached}, nothing restored), `running` waits for the other process's restore
     * (every {@see RESTORE_WAIT_POLL_MILLISECONDS}, at most {@see RESTORE_WAIT_SECONDS}), `none` (a process ended between
     * create and restore) restores it here like an own create. A restore answered ALREADY_RESTORED reads the state the
     * same way. A restore whose outcome is open (no answer, `502 UPSTREAM_UNCLEAR`) reads the state too and never
     * releases: `done` then is the own restore (its answer lost), `none` restores again.
     *
     * Only a definite refusal of the restore releases a sandbox this create made (`created: true`).
     *
     * @param string $workspaceKey
     * @param string|null $poolName the pool of the workspace's rules; null or the default pool = the setting's pool
     * @param array<string, string> $environment
     * @param array<int, array<string, string>> $inlineFiles `[{path, contentBase64, mode?, mtime?}]`
     * @param array<string, mixed>|null $driveBlock the drive block of a live store (instead of files)
     * @return SandboxRunnerClaim|null null when the service has no room (CAPACITY_EXHAUSTED, TENANT_QUOTA_EXCEEDED)
     * @throws SandboxRunnerException
     */
    public function createSandbox(string $workspaceKey, ?string $poolName, array $environment, array $inlineFiles, ?array $driveBlock = null): ?SandboxRunnerClaim
    {
        $createAnswer = $this->requestCreate($workspaceKey, $poolName, $environment);
        if ($createAnswer === null) {
            return null;
        }
        $sandboxRunnerHandle = $this->buildHandleOfAnswer($createAnswer, $poolName);
        $isSelfCreated = ($createAnswer['created'] ?? true) !== false;
        $restoreBody = $driveBlock !== null ? ['mode' => 'drive', 'drive' => $driveBlock] : ['mode' => 'files', 'files' => $inlineFiles];
        try {
            if (!$isSelfCreated && ($sandboxRunnerHandle->token === null || $sandboxRunnerHandle->token === '')) {
                $this->refreshToken($sandboxRunnerHandle);
            }
            $restoreState = $isSelfCreated ? static::RESTORE_STATE_NONE : static::readRestoreStateOfAnswer($createAnswer);
            return $this->restoreOrAttach($sandboxRunnerHandle, $createAnswer, $restoreBody, $isSelfCreated, $restoreState);
        } catch (SandboxRunnerException $sandboxRunnerException) {
            if ($isSelfCreated && !$this->isUnclearRestoreFailure($sandboxRunnerException)) {
                // a definite refusal: the sandbox this create made goes back (the service releases one whose restore
                // failed while writing; one the restore never reached is released here)
                $this->releaseSandboxQuietly($sandboxRunnerHandle->sandboxId);
            }
            throw $sandboxRunnerException;
        } catch (Throwable $throwable) {
            if ($isSelfCreated) {
                $this->releaseSandboxQuietly($sandboxRunnerHandle->sandboxId);
            }
            throw $throwable;
        }
    }

    /**
     * The restore protocol of one claim by the sandbox's `restoreState` (see {@see createSandbox()}).
     *
     * @param SandboxRunnerHandle $sandboxRunnerHandle
     * @param array<string, mixed> $createAnswer
     * @param array<string, mixed> $restoreBody
     * @param bool $isSelfCreated
     * @param string $restoreState the state known at the start
     * @return SandboxRunnerClaim
     * @throws SandboxRunnerException
     */
    protected function restoreOrAttach(SandboxRunnerHandle $sandboxRunnerHandle, array $createAnswer, array $restoreBody, bool $isSelfCreated, string $restoreState): SandboxRunnerClaim
    {
        $waitStartedAt = null;
        $unclearRestores = 0;
        while (true) {
            if ($restoreState === static::RESTORE_STATE_DONE) {
                // after an own restore whose answer was lost the restore is ours: the caller goes on as after its own
                return $unclearRestores > 0
                    ? $this->buildRestoredClaim($sandboxRunnerHandle, $createAnswer, ['restoreAnswerLost' => true], $isSelfCreated)
                    : $this->buildAttachedClaim($sandboxRunnerHandle, $createAnswer, $isSelfCreated);
            }
            if ($restoreState === static::RESTORE_STATE_RUNNING) {
                $waitStartedAt ??= $this->readClockSeconds();
                if ($this->readClockSeconds() - $waitStartedAt >= static::RESTORE_WAIT_SECONDS) {
                    throw SandboxRunnerException::fromRunner(409, SandboxRunnerException::NOT_RESTORED, sprintf('the restore of the sandbox %s did not end within %d s', $sandboxRunnerHandle->sandboxId, static::RESTORE_WAIT_SECONDS));
                }
                $this->pauseMilliseconds(static::RESTORE_WAIT_POLL_MILLISECONDS);
                $restoreState = $this->readRestoreState($sandboxRunnerHandle);
                continue;
            }
            try {
                return $this->buildRestoredClaim($sandboxRunnerHandle, $createAnswer, $this->requestRestore($sandboxRunnerHandle, $restoreBody), $isSelfCreated);
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($sandboxRunnerException->runnerErrorCode === static::ALREADY_RESTORED) {
                    // another restore came first; it ran or runs (a state still `none` is read as running)
                    $restoreState = $this->readRestoreState($sandboxRunnerHandle);
                    $restoreState = $restoreState === static::RESTORE_STATE_NONE ? static::RESTORE_STATE_RUNNING : $restoreState;
                    continue;
                }
                if (!$this->isUnclearRestoreFailure($sandboxRunnerException)) {
                    throw $sandboxRunnerException;
                }
                $unclearRestores++;
                if ($unclearRestores >= static::MAX_UNCLEAR_RESTORES) {
                    throw $sandboxRunnerException;
                }
                $restoreState = $this->readRestoreState($sandboxRunnerHandle);
            }
        }
    }

    /**
     * @param SandboxRunnerException $sandboxRunnerException
     * @return bool whether a restore's outcome is open (it may have run): never a reason to release
     */
    protected function isUnclearRestoreFailure(SandboxRunnerException $sandboxRunnerException): bool
    {
        return in_array($sandboxRunnerException->runnerErrorCode, static::UNCLEAR_RESTORE_CODES, true)
            || ($sandboxRunnerException->runnerErrorCode === SandboxRunnerException::NOT_RESTORED);
    }

    /**
     * `GET /v1/sandboxes/{id}`: the sandbox's `restoreState`.
     *
     * @param SandboxRunnerHandle $sandboxRunnerHandle
     * @return string one of {@see RESTORE_STATES}
     * @throws SandboxRunnerException SANDBOX_GONE when the sandbox ended (a failed restore releases it)
     */
    protected function readRestoreState(SandboxRunnerHandle $sandboxRunnerHandle): string
    {
        return static::readRestoreStateOfAnswer($this->requestControlJson('GET', $this->buildSandboxPath($sandboxRunnerHandle->sandboxId), [], static::DEFAULT_CALL_TIMEOUT_SECONDS));
    }

    /**
     * @param array<string, mixed> $sandboxAnswer a create answer or the sandbox view
     * @return string
     * @throws SandboxRunnerException the answer carries no known `restoreState`
     */
    public static function readRestoreStateOfAnswer(array $sandboxAnswer): string
    {
        $restoreState = $sandboxAnswer['restoreState'] ?? null;
        if (!is_string($restoreState) || !in_array($restoreState, static::RESTORE_STATES, true)) {
            throw SandboxRunnerException::fromRunner(200, 'INVALID_ANSWER', 'the sandbox answer carries no restoreState (none, running, done)');
        }
        return $restoreState;
    }

    /**
     * The claim of a sandbox this claim restored.
     *
     * @param SandboxRunnerHandle $sandboxRunnerHandle
     * @param array<string, mixed> $createAnswer
     * @param array<string, mixed> $restoreAnswer
     * @param bool $isSelfCreated
     * @return SandboxRunnerClaim
     */
    protected function buildRestoredClaim(SandboxRunnerHandle $sandboxRunnerHandle, array $createAnswer, array $restoreAnswer, bool $isSelfCreated): SandboxRunnerClaim
    {
        unset($createAnswer['token']);
        $sandboxRunnerClaim = new SandboxRunnerClaim();
        $sandboxRunnerClaim->setRunnerHandle($sandboxRunnerHandle);
        $sandboxRunnerClaim->isSelfCreated = $isSelfCreated;
        $sandboxRunnerClaim->restoredFiles = (int)($restoreAnswer['restoredFiles'] ?? 0);
        $sandboxRunnerClaim->claimAnswer = ['sessionId' => $sandboxRunnerHandle->sandboxId] + $restoreAnswer + $createAnswer;
        return $sandboxRunnerClaim;
    }

    /**
     * The claim of a sandbox another process restored: its handle (a token fetched when the create answer carried
     * none), nothing restored.
     *
     * @param SandboxRunnerHandle $sandboxRunnerHandle
     * @param array<string, mixed> $createAnswer
     * @param bool $isSelfCreated
     * @return SandboxRunnerClaim
     * @throws SandboxRunnerException
     */
    protected function buildAttachedClaim(SandboxRunnerHandle $sandboxRunnerHandle, array $createAnswer, bool $isSelfCreated = false): SandboxRunnerClaim
    {
        if ($sandboxRunnerHandle->token === null || $sandboxRunnerHandle->token === '') {
            $this->refreshToken($sandboxRunnerHandle);
        }
        unset($createAnswer['token']);
        $sandboxRunnerClaim = new SandboxRunnerClaim();
        $sandboxRunnerClaim->setRunnerHandle($sandboxRunnerHandle);
        $sandboxRunnerClaim->isAttached = true;
        $sandboxRunnerClaim->isSelfCreated = $isSelfCreated;
        $sandboxRunnerClaim->claimAnswer = ['sessionId' => $sandboxRunnerHandle->sandboxId] + $createAnswer;
        return $sandboxRunnerClaim;
    }

    /**
     * `POST /v1/sandboxes/{id}/token`: a new token for the handle (replaced in place).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @return void
     * @throws SandboxRunnerException SANDBOX_GONE / SANDBOX_NOT_FOUND when the sandbox ended
     */
    public function refreshToken(SandboxRunnerHandle $runnerHandle): void
    {
        $body = [];
        $tokenTtlSeconds = $this->getSettings()->tokenTtlSeconds;
        if ($tokenTtlSeconds !== null && $tokenTtlSeconds > 0) {
            $body['ttlSeconds'] = $tokenTtlSeconds;
        }
        $tokenAnswer = $this->requestControlJson('POST', $this->buildSandboxPath($runnerHandle->sandboxId, 'token'), [RequestOptions::JSON => (object)$body], static::DEFAULT_CALL_TIMEOUT_SECONDS);
        $token = $tokenAnswer['token'] ?? null;
        if (!is_string($token) || $token === '') {
            throw SandboxRunnerException::fromRunner(200, 'INVALID_ANSWER', 'the token answer carries no token');
        }
        $runnerHandle->token = $token;
        $runnerHandle->tokenExpiresAt = static::parseMoment($tokenAnswer['tokenExpiresAt'] ?? null);
        if (is_string($tokenAnswer['url'] ?? null) && $tokenAnswer['url'] !== '') {
            $runnerHandle->url = rtrim($this->resolveUrl($tokenAnswer['url']), '/');
        }
    }

    public function releaseSession(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->requestControlJson('DELETE', $this->buildSandboxPath($runnerHandle->sandboxId), [], static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    /**
     * `GET /v1/sandboxes`: every live sandbox of the tenant (all pages).
     *
     * @param string|null $workspaceKey only the sandbox of this key
     * @return array<int, array<string, mixed>> the list entries
     * @throws SandboxRunnerException
     */
    public function listSandboxes(?string $workspaceKey = null): array
    {
        $sandboxes = [];
        $cursor = null;
        for ($page = 0; $page < 50; $page++) {
            $query = ['limit' => 200];
            if ($workspaceKey !== null) {
                $query['workspaceKey'] = $workspaceKey;
            }
            if ($cursor !== null) {
                $query['cursor'] = $cursor;
            }
            $listAnswer = $this->requestControlJson('GET', SandboxServiceContract::ROUTE_SANDBOXES, [RequestOptions::QUERY => $query], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS);
            foreach ((array)($listAnswer['sandboxes'] ?? []) as $sandbox) {
                if (is_array($sandbox)) {
                    $sandboxes[] = $sandbox;
                }
            }
            $cursor = is_string($listAnswer['nextCursor'] ?? null) && $listAnswer['nextCursor'] !== '' ? $listAnswer['nextCursor'] : null;
            if ($cursor === null) {
                break;
            }
        }
        return $sandboxes;
    }

    /**
     * A handle for a sandbox known only from the list (no token yet: the first data call fetches one).
     *
     * @param array<string, mixed> $sandboxEntry an entry of {@see listSandboxes()}
     * @return SandboxRunnerHandle
     */
    public function buildHandleOfListedSandbox(array $sandboxEntry): SandboxRunnerHandle
    {
        return $this->buildHandleOfAnswer($sandboxEntry, is_string($sandboxEntry['pool'] ?? null) ? $sandboxEntry['pool'] : null);
    }

    /**
     * `GET /healthz` of the service (no key): status and API version.
     *
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function readServiceHealth(): array
    {
        $response = $this->sendRequest($this->getHttpClient(), 'GET', $this->buildControlUrl(SandboxServiceContract::ROUTE_HEALTH), [RequestOptions::HEADERS => $this->getSettings()->extraHeaders], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS, 'the sandbox service', static::CONNECT_TIMEOUT_SECONDS * 3);
        return $this->decodeJsonObject($response, 'the sandbox service');
    }

    /**
     * `GET /v1/me`: the tenant, key id, scopes, quota and usage of the API key.
     *
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function readMe(): array
    {
        return $this->requestControlJson('GET', SandboxServiceContract::ROUTE_ME, [], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS);
    }

    /**
     * `GET /v1/pools`: the pools the tenant may use, with size, idle pods and the runner of each.
     *
     * @return array<int, array<string, mixed>>
     * @throws SandboxRunnerException
     */
    public function listPools(): array
    {
        $poolsAnswer = $this->requestControlJson('GET', SandboxServiceContract::ROUTE_POOLS, [], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS);
        return array_values(array_filter((array)($poolsAnswer['pools'] ?? []), 'is_array'));
    }

    public function findProcesses(SandboxRunnerHandle $runnerHandle): array
    {
        return SandboxDirectRunnerTransportService::buildProcesses($this->requestInspect($runnerHandle, 'processes', null));
    }

    public function findRecentExecs(SandboxRunnerHandle $runnerHandle, int $limit): array
    {
        $historyAnswer = $this->requestInspect($runnerHandle, 'history', max(1, min($limit, static::MAX_RECENT_EXECS)));
        if (!isset($historyAnswer['execs']) && isset($historyAnswer['history'])) {
            $historyAnswer['execs'] = $historyAnswer['history'];
        }
        return SandboxDirectRunnerTransportService::buildExecRecords($historyAnswer);
    }

    public function findSessionEvents(SandboxRunnerHandle $runnerHandle, int $limit): array
    {
        return SandboxDirectRunnerTransportService::buildSessionEvents($this->requestInspect($runnerHandle, 'events', max(1, min($limit, static::MAX_SESSION_EVENTS))));
    }

    public function readDiskUsage(SandboxRunnerHandle $runnerHandle): SandboxRunnerDiskUsage
    {
        return SandboxRunnerDiskUsage::fromArray($this->requestInspect($runnerHandle, 'disk', null));
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Data plane
    // ---------------------------------------------------------------------------------------------------------------

    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array
    {
        $waitSeconds = $background ? 0 : min($this->getSettings()->getEffectiveWaitSeconds(), max(0, $timeoutSeconds));
        $body = ['command' => $command, 'shell' => $shellName, 'timeoutSeconds' => $timeoutSeconds, 'waitSeconds' => $waitSeconds];
        if ($cwd !== null && $cwd !== '') {
            $body['cwd'] = $cwd;
        }
        if ($background) {
            $body['background'] = true;
        }
        $body['clientExecId'] = $this->buildClientExecId();
        $startAnswer = $this->requestExecStart($runnerHandle, $body, $waitSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS);
        $execId = (string)($startAnswer['execId'] ?? '');
        if ($execId === '') {
            throw SandboxRunnerException::fromRunner(201, 'INVALID_ANSWER', 'the exec answer carries no execId');
        }
        if ($background) {
            return static::isFinishedView($startAnswer) ? static::buildJobView($startAnswer, $execId) : ['jobId' => $execId, 'state' => 'running'];
        }
        if ($outputListener === null && static::isFinishedView($startAnswer) && is_array($startAnswer['result'] ?? null)) {
            return static::buildExecResult($startAnswer['result'], $execId);
        }
        // a listener gets the output of a command that finished in the start answer too: its events from the start
        return $this->followExec($runnerHandle, $execId, $timeoutSeconds, $outputListener);
    }

    /**
     * `POST {url}/execs` with the start's `clientExecId`: a start whose outcome is open, or that was not sent, is
     * repeated with the same id over the outage window of the follow (more than {@see MAX_FOLLOW_FAILURES_IN_A_ROW}
     * failures in a row AND at least {@see FOLLOW_OUTAGE_SECONDS}); the runner starts the command once and answers a
     * repeat with the first start's view. Past the window: UNAVAILABLE when nothing was ever sent (nothing ran; no new
     * sandbox is created for it), NO_ANSWER when an attempt may have reached the runner (never run again).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param array<string, mixed> $body
     * @param int|float $timeoutSeconds
     * @return array<string, mixed> the start answer
     * @throws SandboxRunnerException
     */
    protected function requestExecStart(SandboxRunnerHandle $runnerHandle, array $body, int|float $timeoutSeconds): array
    {
        $failuresInARow = 0;
        $outageStartedAt = null;
        $hasUnclearAttempt = false;
        while (true) {
            try {
                return $this->decodeJsonObject($this->requestData($runnerHandle, 'POST', '/execs', [RequestOptions::JSON => $body], $timeoutSeconds), 'the sandbox service');
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($hasUnclearAttempt && $sandboxRunnerException->hasSessionEnded()) {
                    // the command may have started in the sandbox that ended: never run it again elsewhere
                    throw SandboxRunnerException::fromRunner($sandboxRunnerException->runnerStatusCode, SandboxRunnerException::NO_ANSWER, 'the sandbox ended while the start of a command was unclear (' . $sandboxRunnerException->runnerErrorCode . ')', $sandboxRunnerException->runnerErrorBody);
                }
                if (!in_array($sandboxRunnerException->runnerErrorCode, static::FOLLOW_RETRY_CODES, true)) {
                    throw $sandboxRunnerException;
                }
                $hasUnclearAttempt = $hasUnclearAttempt || !in_array($sandboxRunnerException->runnerErrorCode, static::NOT_FORWARDED_CODES, true);
                $failuresInARow++;
                $outageStartedAt ??= $this->readClockSeconds();
                if ($this->hasFollowOutageLasted($failuresInARow, $outageStartedAt)) {
                    $outageText = sprintf('%d calls in %d s (%s)', $failuresInARow, (int)($this->readClockSeconds() - $outageStartedAt), $sandboxRunnerException->runnerErrorCode);
                    if (!$hasUnclearAttempt) {
                        throw SandboxRunnerException::fromRunner(503, SandboxRunnerException::UNAVAILABLE, 'the sandbox service took no start of the command after ' . $outageText . '; nothing ran');
                    }
                    throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, 'no answer to the start of the command after ' . $outageText . '; it may have run');
                }
                $this->pauseMilliseconds(min(4000, static::FOLLOW_RETRY_PAUSE_MILLISECONDS * (2 ** min(4, $failuresInARow - 1))));
            }
        }
    }

    /**
     * A random `clientExecId` (1–64 of `[A-Za-z0-9_-]`) for one start (a test seam).
     *
     * @return string
     */
    protected function buildClientExecId(): string
    {
        return 'php-' . bin2hex(random_bytes(12));
    }

    /**
     * Posts the answers of a paused command and follows on. `continue` is repeated over the outage window of the
     * follow (the runner answers requests it answered already with 202, without effect); the answered request ids
     * are noted only after the runner took them. A `continue` that fails for good forgets the exec's state here and is
     * thrown (NO_ANSWER past the window: the drive store tells the agent what already happened on its side).
     */
    public function continueExec(SandboxRunnerHandle $runnerHandle, int|string $execReference, array $responses, int $timeoutSeconds, ?callable $outputListener = null): array
    {
        $execId = (string)$execReference;
        try {
            $this->requestContinue($runnerHandle, $execId, $responses);
        } catch (SandboxRunnerException $sandboxRunnerException) {
            $this->forgetExecState($execId);
            throw $sandboxRunnerException;
        }
        foreach ($responses as $response) {
            $requestId = (string)($response['requestId'] ?? '');
            if ($requestId !== '') {
                $this->answeredRequestIdsByExecId[$execId][$requestId] = true;
            }
        }
        return $this->followExec($runnerHandle, $execId, $timeoutSeconds, $outputListener);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @param array<int, array<string, mixed>> $responses
     * @return void
     * @throws SandboxRunnerException
     */
    protected function requestContinue(SandboxRunnerHandle $runnerHandle, string $execId, array $responses): void
    {
        $failuresInARow = 0;
        $outageStartedAt = null;
        while (true) {
            try {
                $this->requestData($runnerHandle, 'POST', '/execs/' . rawurlencode($execId) . '/continue', [RequestOptions::JSON => ['responses' => $responses]], static::DEFAULT_CALL_TIMEOUT_SECONDS);
                return;
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if (!in_array($sandboxRunnerException->runnerErrorCode, static::FOLLOW_RETRY_CODES, true)) {
                    throw $sandboxRunnerException;
                }
                $failuresInARow++;
                $outageStartedAt ??= $this->readClockSeconds();
                if ($this->hasFollowOutageLasted($failuresInARow, $outageStartedAt)) {
                    throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, sprintf('the sandbox did not confirm the answers of the command %s after %d calls in %d s (%s)', $execId, $failuresInARow, (int)($this->readClockSeconds() - $outageStartedAt), $sandboxRunnerException->runnerErrorCode));
                }
                $this->pauseMilliseconds(min(4000, static::FOLLOW_RETRY_PAUSE_MILLISECONDS * (2 ** min(4, $failuresInARow - 1))));
            }
        }
    }

    /**
     * Forgets this process's cursor and answered requests of an exec (it ended, or its caller gave up).
     *
     * @param string $execId
     * @return void
     */
    protected function forgetExecState(string $execId): void
    {
        unset($this->eventCursorsByExecId[$execId], $this->answeredRequestIdsByExecId[$execId]);
    }

    /**
     * Keeps at most {@see MAX_KEPT_EXEC_STATES} execs' state (the oldest go first): a paused exec whose caller never
     * continues must not grow a long-running worker.
     *
     * @return void
     */
    protected function trimExecStates(): void
    {
        while (count($this->eventCursorsByExecId) > static::MAX_KEPT_EXEC_STATES) {
            unset($this->eventCursorsByExecId[array_key_first($this->eventCursorsByExecId)]);
        }
        while (count($this->answeredRequestIdsByExecId) > static::MAX_KEPT_EXEC_STATES) {
            unset($this->answeredRequestIdsByExecId[array_key_first($this->answeredRequestIdsByExecId)]);
        }
    }

    /**
     * Follows the events of a running command with a cursor until it ends (`exit`) or pauses (`request`). Each call
     * waits at most `waitSeconds` on the service (with `waitSeconds` 0 the calls are spaced by
     * {@see NON_BLOCKING_POLL_PAUSE_MILLISECONDS}); a cut connection, a call that times out or an edge that briefly
     * reaches no runner is asked again from the last cursor. The end result (`end` with reason `exit`, or an `exit`
     * without its result) is read under the same handling: once a command started, no failure leaves here as one
     * before its start. Gives up as NO_ANSWER once more than {@see MAX_FOLLOW_FAILURES_IN_A_ROW} calls in a row
     * brought nothing AND the first of them is at least {@see FOLLOW_OUTAGE_SECONDS} ago (a restarted service is
     * waited for), or when the command runs past its timeout plus the margin (the command may still run: it is not
     * repeated). The exec's state here (cursor, answered requests) is kept only while it pauses.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @param int $timeoutSeconds the command's timeout
     * @param callable(string, string): void|null $outputListener
     * @return array<string, mixed> the exec result, or the DRIVE_REQUESTS answer of a pause
     * @throws SandboxRunnerException
     */
    public function followExec(SandboxRunnerHandle $runnerHandle, string $execId, int $timeoutSeconds, ?callable $outputListener = null): array
    {
        $cursor = $this->eventCursorsByExecId[$execId] ?? 0;
        unset($this->eventCursorsByExecId[$execId]);
        $isPaused = false;
        try {
            $followAnswer = $this->followExecFromCursor($runnerHandle, $execId, $timeoutSeconds, $outputListener, $cursor);
            $isPaused = ($followAnswer['status'] ?? null) === 'DRIVE_REQUESTS';
            return $followAnswer;
        } finally {
            if ($isPaused) {
                $this->trimExecStates();
            } else {
                $this->forgetExecState($execId);
            }
        }
    }

    /**
     * The loop of {@see followExec()} and of the window follow ({@see followExecWithinWindow()}). With a window end the
     * loop stops at it and answers null (the command still runs; nothing is asked of it), and an events call waits at
     * most the rest of the window.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @param int $timeoutSeconds
     * @param callable(string, string): void|null $outputListener
     * @param int $cursor
     * @param float|null $windowEndsAt clock seconds of the end of the window; null = follow until the end
     * @return array<string, mixed>|null the exec result or the DRIVE_REQUESTS answer; null only when the window ended
     * @throws SandboxRunnerException
     */
    protected function followExecFromCursor(SandboxRunnerHandle $runnerHandle, string $execId, int $timeoutSeconds, ?callable $outputListener, int $cursor, ?float $windowEndsAt = null): ?array
    {
        $waitSeconds = $this->getSettings()->getEffectiveWaitSeconds();
        $deadline = $this->readClockSeconds() + $timeoutSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS + $waitSeconds;
        $failuresInARow = 0;
        $outageStartedAt = null;
        $needsResult = false;
        while (true) {
            if (!$needsResult && $windowEndsAt !== null && $this->readClockSeconds() >= $windowEndsAt) {
                return null;
            }
            if ($this->readClockSeconds() > $deadline) {
                throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, 'the command ' . $execId . ' did not end within its timeout (it may still run)');
            }
            $callWaitSeconds = $windowEndsAt === null || $waitSeconds === 0 ? $waitSeconds : min($waitSeconds, max(1, (int)ceil($windowEndsAt - $this->readClockSeconds())));
            try {
                if ($needsResult) {
                    return $this->readFinishedExecResult($runnerHandle, $execId);
                }
                $response = $this->requestData(
                    $runnerHandle,
                    'GET',
                    '/execs/' . rawurlencode($execId) . '/events',
                    [RequestOptions::QUERY => ['after' => $cursor, 'waitSeconds' => $callWaitSeconds], RequestOptions::STREAM => true, RequestOptions::HEADERS => ['Accept' => 'application/x-ndjson']],
                    $callWaitSeconds + static::EVENTS_CALL_MARGIN_SECONDS
                );
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($sandboxRunnerException->hasSessionEnded()) {
                    throw SandboxRunnerException::fromRunner(
                        $sandboxRunnerException->runnerStatusCode,
                        SandboxRunnerException::NO_ANSWER,
                        'the sandbox ended while the command ' . $execId . ' ran (' . $sandboxRunnerException->runnerErrorCode . ')',
                        $sandboxRunnerException->runnerErrorBody
                    );
                }
                if (!in_array($sandboxRunnerException->runnerErrorCode, static::FOLLOW_RETRY_CODES, true)) {
                    throw $sandboxRunnerException;
                }
                $failuresInARow++;
                $outageStartedAt ??= $this->readClockSeconds();
                if ($this->hasFollowOutageLasted($failuresInARow, $outageStartedAt)) {
                    throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, sprintf('no %s of the command %s after %d calls in %d s (%s)', $needsResult ? 'result' : 'events', $execId, $failuresInARow, (int)($this->readClockSeconds() - $outageStartedAt), $sandboxRunnerException->runnerErrorCode));
                }
                $this->pauseMilliseconds(min(4000, static::FOLLOW_RETRY_PAUSE_MILLISECONDS * (2 ** min(4, $failuresInARow - 1))));
                continue;
            }
            $hasProgress = false;
            $hasEnded = false;
            $stream = $response->getBody();
            try {
                while (!$stream->eof()) {
                    $line = trim(Utils::readLine($stream));
                    if ($line === '') {
                        continue;
                    }
                    $event = json_decode($line, true);
                    if (!is_array($event) || !is_string($event['type'] ?? null)) {
                        continue;
                    }
                    $eventType = $event['type'];
                    if (isset($event['seq']) && is_numeric($event['seq'])) {
                        $eventSeq = (int)$event['seq'];
                        if ($eventSeq <= $cursor) {
                            // a line the last call delivered already (a resumed stream may repeat)
                            continue;
                        }
                        $cursor = $eventSeq;
                    }
                    $hasProgress = true;
                    switch ($eventType) {
                        case SandboxServiceContract::EVENT_STDOUT:
                        case SandboxServiceContract::EVENT_STDERR:
                            if ($outputListener !== null) {
                                $outputListener($eventType, static::decodeEventData($event));
                            }
                            break;
                        case SandboxServiceContract::EVENT_GAP:
                            $cursor = max($cursor, (int)($event['to'] ?? $cursor));
                            if ($outputListener !== null) {
                                $outputListener(SandboxServiceContract::EVENT_GAP, sprintf('[%d bytes of output skipped; the whole output is in the spill file]', (int)($event['droppedBytes'] ?? 0)));
                            }
                            break;
                        case SandboxServiceContract::EVENT_REQUEST:
                            if ($this->isAnsweredRequestEvent($execId, $event)) {
                                break;
                            }
                            $this->eventCursorsByExecId[$execId] = $cursor;
                            return [
                                'status' => 'DRIVE_REQUESTS',
                                'execId' => $execId,
                                'driveRequests' => array_values(array_filter((array)($event['requests'] ?? []), 'is_array')),
                                'deadline' => $event['deadline'] ?? null,
                            ];
                        case SandboxServiceContract::EVENT_EXIT:
                            if (is_array($event['result'] ?? null)) {
                                return static::buildExecResult($event['result'], $execId);
                            }
                            $needsResult = true;
                            break 2;
                        case SandboxServiceContract::EVENT_END:
                            $hasEnded = true;
                            if (($event['reason'] ?? '') === SandboxServiceContract::END_REASON_EXIT) {
                                $needsResult = true;
                                break 2;
                            }
                            if (isset($event['next']) && is_numeric($event['next'])) {
                                $cursor = max($cursor, (int)$event['next']);
                            }
                            break 2;
                        default:
                            // heartbeat, resumed and types a later service adds: the command is alive
                            break;
                    }
                }
            } catch (RuntimeException) {
                // the connection was cut while reading: ask again from the cursor
            }
            if ($needsResult) {
                $failuresInARow = 0;
                $outageStartedAt = null;
                continue;
            }
            if ($hasEnded || $hasProgress) {
                $failuresInARow = 0;
                $outageStartedAt = null;
                if ($waitSeconds === 0) {
                    // the service answers at once without a wait: no unbraked poll loop
                    $this->pauseMilliseconds(static::NON_BLOCKING_POLL_PAUSE_MILLISECONDS);
                }
                continue;
            }
            $failuresInARow++;
            $outageStartedAt ??= $this->readClockSeconds();
            if ($this->hasFollowOutageLasted($failuresInARow, $outageStartedAt)) {
                throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, sprintf('no events of the command %s after %d calls in %d s', $execId, $failuresInARow, (int)($this->readClockSeconds() - $outageStartedAt)));
            }
            $this->pauseMilliseconds(min(4000, static::FOLLOW_RETRY_PAUSE_MILLISECONDS * (2 ** min(4, $failuresInARow - 1))));
        }
    }

    /**
     * Whether the follow gives up: more than {@see MAX_FOLLOW_FAILURES_IN_A_ROW} calls in a row brought nothing and the
     * first of them is at least {@see FOLLOW_OUTAGE_SECONDS} ago.
     *
     * @param int $failuresInARow
     * @param float $outageStartedAt clock seconds of the first failed call in the row
     * @return bool
     */
    protected function hasFollowOutageLasted(int $failuresInARow, float $outageStartedAt): bool
    {
        return $failuresInARow > static::MAX_FOLLOW_FAILURES_IN_A_ROW && $this->readClockSeconds() - $outageStartedAt >= static::FOLLOW_OUTAGE_SECONDS;
    }

    public function readJob(SandboxRunnerHandle $runnerHandle, string $jobId, bool $kill): array
    {
        try {
            if ($kill) {
                $execView = $this->decodeJsonObject($this->requestData($runnerHandle, 'POST', '/execs/' . rawurlencode($jobId) . '/kill', [RequestOptions::JSON => ['signal' => 'KILL']], static::DEFAULT_CALL_TIMEOUT_SECONDS), 'the sandbox service');
                if (!static::isFinishedView($execView)) {
                    $execView = $this->readExecView($runnerHandle, $jobId);
                }
            } else {
                $execView = $this->readExecView($runnerHandle, $jobId);
            }
        } catch (SandboxRunnerException $sandboxRunnerException) {
            if ($sandboxRunnerException->runnerErrorCode === SandboxRunnerException::EXEC_NOT_FOUND) {
                throw SandboxRunnerException::fromRunner($sandboxRunnerException->runnerStatusCode, SandboxRunnerException::JOB_NOT_FOUND, 'no such job', $sandboxRunnerException->runnerErrorBody);
            }
            throw $sandboxRunnerException;
        }
        return static::buildJobView($execView, $jobId);
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Detaching (SandboxDetachableExecTransport)
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * Like {@see execute()} in the foreground (the same start with a `clientExecId`, `waitSeconds` at most the
     * window), but the follow ends at the window: a command that still runs then is left as it is (no NO_ANSWER, no
     * kill) and answered as still running.
     */
    public function executeWithinWindow(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, int $windowSeconds, ?callable $outputListener = null): SandboxExecWindowResult
    {
        $windowEndsAt = $this->readClockSeconds() + max(0, $windowSeconds);
        $waitSeconds = min($this->getSettings()->getEffectiveWaitSeconds(), max(0, $timeoutSeconds), max(0, $windowSeconds));
        $body = ['command' => $command, 'shell' => $shellName, 'timeoutSeconds' => $timeoutSeconds, 'waitSeconds' => $waitSeconds];
        if ($cwd !== null && $cwd !== '') {
            $body['cwd'] = $cwd;
        }
        $body['clientExecId'] = $this->buildClientExecId();
        $startAnswer = $this->requestExecStart($runnerHandle, $body, $waitSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS);
        $execId = (string)($startAnswer['execId'] ?? '');
        if ($execId === '') {
            throw SandboxRunnerException::fromRunner(201, 'INVALID_ANSWER', 'the exec answer carries no execId');
        }
        if ($outputListener === null && static::isFinishedView($startAnswer) && is_array($startAnswer['result'] ?? null)) {
            return SandboxExecWindowResult::ended($execId, static::buildExecResult($startAnswer['result'], $execId), null, $windowEndsAt - $this->readClockSeconds());
        }
        return $this->followExecWithinWindow($runnerHandle, $execId, $timeoutSeconds, $windowEndsAt, $outputListener);
    }

    /**
     * Posts the answers of a paused command (repeated over the outage window like {@see continueExec()}) and follows
     * on from the kept cursor until the window ends; with a window of 0 nothing is followed.
     */
    public function continueExecWithinWindow(SandboxRunnerHandle $runnerHandle, string $execId, array $responses, int $timeoutSeconds, int $windowSeconds, ?callable $outputListener = null): SandboxExecWindowResult
    {
        try {
            $this->requestContinue($runnerHandle, $execId, $responses);
        } catch (SandboxRunnerException $sandboxRunnerException) {
            $this->forgetExecState($execId);
            throw $sandboxRunnerException;
        }
        if ($windowSeconds <= 0) {
            // no follow in this process: neither the cursor nor the answered requests are needed here any more
            $this->forgetExecState($execId);
            return SandboxExecWindowResult::stillRunning($execId, null);
        }
        foreach ($responses as $response) {
            $requestId = (string)($response['requestId'] ?? '');
            if ($requestId !== '') {
                $this->answeredRequestIdsByExecId[$execId][$requestId] = true;
            }
        }
        return $this->followExecWithinWindow($runnerHandle, $execId, $timeoutSeconds, $this->readClockSeconds() + $windowSeconds, $outputListener);
    }

    public function readExec(SandboxRunnerHandle $runnerHandle, string $execId): SandboxExecView
    {
        $sandboxExecView = SandboxExecView::fromServiceExecView($this->readExecView($runnerHandle, $execId));
        if ($sandboxExecView->execId === '') {
            $sandboxExecView->execId = $execId;
        }
        return $sandboxExecView;
    }

    public function killExec(SandboxRunnerHandle $runnerHandle, string $execId): void
    {
        try {
            $this->requestData($runnerHandle, 'POST', '/execs/' . rawurlencode($execId) . '/kill', [RequestOptions::JSON => ['signal' => 'KILL']], static::DEFAULT_CALL_TIMEOUT_SECONDS);
        } catch (SandboxRunnerException $sandboxRunnerException) {
            if ($sandboxRunnerException->runnerErrorCode !== SandboxRunnerException::EXEC_NOT_FOUND) {
                throw $sandboxRunnerException;
            }
        } finally {
            $this->forgetExecState($execId);
        }
    }

    /**
     * Follows a command from the kept cursor until it ends, pauses or the window ends. The output it prints meanwhile
     * goes to the listener and its end is kept for the answer ({@see SandboxExecWindowResult::$outputSoFar}). A paused
     * command keeps its cursor (the continue follows on from it); otherwise the exec's state here is forgotten.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @param int $timeoutSeconds
     * @param float $windowEndsAt clock seconds
     * @param callable(string, string): void|null $outputListener
     * @return SandboxExecWindowResult
     * @throws SandboxRunnerException
     */
    protected function followExecWithinWindow(SandboxRunnerHandle $runnerHandle, string $execId, int $timeoutSeconds, float $windowEndsAt, ?callable $outputListener): SandboxExecWindowResult
    {
        $cursor = $this->eventCursorsByExecId[$execId] ?? 0;
        unset($this->eventCursorsByExecId[$execId]);
        $sandboxExecOutputCollector = SandboxExecOutputCollector::create($outputListener);
        $isPaused = false;
        try {
            $followAnswer = $this->followExecFromCursor($runnerHandle, $execId, $timeoutSeconds, $sandboxExecOutputCollector->collectOutput(...), $cursor, $windowEndsAt);
            $secondsLeftInWindow = $windowEndsAt - $this->readClockSeconds();
            $outputText = $sandboxExecOutputCollector->findOutputSoFar();
            if ($followAnswer === null) {
                return SandboxExecWindowResult::stillRunning($execId, $outputText);
            }
            if (($followAnswer['status'] ?? null) === 'DRIVE_REQUESTS') {
                $isPaused = true;
                return SandboxExecWindowResult::paused($execId, $followAnswer, $outputText, $secondsLeftInWindow);
            }
            return SandboxExecWindowResult::ended($execId, $followAnswer, $outputText, $secondsLeftInWindow);
        } finally {
            if ($isPaused) {
                $this->trimExecStates();
            } else {
                $this->forgetExecState($execId);
            }
        }
    }

    public function callDrive(SandboxRunnerHandle $runnerHandle, string $method, string $driveCall, ?array $body = null): array
    {
        $options = $body !== null ? [RequestOptions::JSON => (object)$body] : [];
        return $this->decodeJsonObject($this->requestData($runnerHandle, $method, '/drive/' . rawurlencode($driveCall), $options, static::DEFAULT_CALL_TIMEOUT_SECONDS * 3), 'the sandbox service');
    }

    public function readFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, int $timeoutSeconds): string
    {
        return (string)$this->requestData($runnerHandle, 'GET', '/files/' . static::encodePath($relativePath), [], max(1, $timeoutSeconds))->getBody();
    }

    public function readDriveBlobBytes(SandboxRunnerHandle $runnerHandle, string $sha256, int $timeoutSeconds): string
    {
        return (string)$this->requestData($runnerHandle, 'GET', '/drive/blobs/' . rawurlencode($sha256), [], max(1, $timeoutSeconds))->getBody();
    }

    public function writeFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, string $bytes, ?string $mode = null, ?string $mtime = null): array
    {
        return $this->decodeJsonObject(
            $this->requestData($runnerHandle, 'PUT', '/files/' . static::encodePath($relativePath), SandboxDirectRunnerTransportService::buildFileWriteOptions($bytes, $mode, $mtime), static::DEFAULT_CALL_TIMEOUT_SECONDS),
            'the sandbox service'
        );
    }

    public function readManifest(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->decodeJsonObject($this->requestData($runnerHandle, 'GET', '/manifest', [], static::DEFAULT_CALL_TIMEOUT_SECONDS), 'the sandbox service');
    }

    public function listDirectory(SandboxRunnerHandle $runnerHandle, string $relativePath): SandboxRunnerDirectoryListing
    {
        $options = $relativePath !== '' ? [RequestOptions::QUERY => ['path' => $relativePath]] : [];
        return SandboxRunnerDirectoryListing::fromArray($this->decodeJsonObject($this->requestData($runnerHandle, 'GET', '/files', $options, static::DEFAULT_CALL_TIMEOUT_SECONDS), 'the sandbox service'));
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Settings, client, test seams
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * The settings of `AI.Sandbox.runner.service`: `url`, `apiKey` and `extraHeaders` replaced by their env variables
     * (`AI_SANDBOX_SERVICE_URL`, `…_API_KEY`, `…_EXTRA_HEADERS`) when those are set; `pool`, `waitSeconds` and
     * `tokenTtlSeconds` are settings (configuration only).
     *
     * @return SandboxServiceSettings
     */
    public function getSettings(): SandboxServiceSettings
    {
        if ($this->sandboxServiceSettings !== null) {
            return $this->sandboxServiceSettings;
        }
        $sandboxServiceSettings = new SandboxServiceSettings();
        $sandboxServiceSettings->url = rtrim(trim((string)(SandboxRunnerClientService::readSettingWithEnvOverride('service.url') ?? '')), '/');
        $sandboxServiceSettings->apiKey = trim((string)(SandboxRunnerClientService::readSettingWithEnvOverride('service.apiKey') ?? ''));
        $pool = trim((string)(SandboxRunnerClientService::readSettingWithEnvOverride('service.pool') ?? ''));
        $sandboxServiceSettings->pool = $pool !== '' ? $pool : null;
        $waitSeconds = SandboxRunnerClientService::readSettingWithEnvOverride('service.waitSeconds');
        $sandboxServiceSettings->waitSeconds = is_numeric($waitSeconds) ? (int)$waitSeconds : SandboxServiceSettings::DEFAULT_WAIT_SECONDS;
        $tokenTtlSeconds = SandboxRunnerClientService::readSettingWithEnvOverride('service.tokenTtlSeconds');
        $sandboxServiceSettings->tokenTtlSeconds = is_numeric($tokenTtlSeconds) && (int)$tokenTtlSeconds > 0 ? (int)$tokenTtlSeconds : null;
        $extraHeadersEnvName = SandboxRunnerClientService::findEnvNameOfSetting('service.extraHeaders');
        $extraHeadersEnvValue = is_string($extraHeadersEnvName) && $extraHeadersEnvName !== '' ? Config::getEnv($extraHeadersEnvName) : null;
        $sandboxServiceSettings->extraHeaders = SandboxServiceSettings::parseExtraHeaders(
            is_string($extraHeadersEnvValue) && trim($extraHeadersEnvValue) !== '' ? $extraHeadersEnvValue : Config::get('AI.Sandbox.runner.service.extraHeaders')
        );
        return $sandboxServiceSettings;
    }

    /**
     * Uses the given settings instead of the configuration (tests, a host that builds them itself); null = configuration.
     *
     * @param SandboxServiceSettings|null $sandboxServiceSettings
     * @return void
     */
    public function useSettings(?SandboxServiceSettings $sandboxServiceSettings): void
    {
        $this->sandboxServiceSettings = $sandboxServiceSettings;
    }

    /**
     * Uses the given HTTP client (tests with a mock handler); null = the default client.
     *
     * @param Client|null $client
     * @return void
     */
    public function useHttpClient(?Client $client): void
    {
        $this->httpClient = $client;
    }

    /**
     * @return Client
     */
    protected function getHttpClient(): Client
    {
        return $this->httpClient ??= new Client();
    }

    /**
     * The clock of the follow's deadline and outage (a test seam).
     *
     * @return float unix seconds
     */
    protected function readClockSeconds(): float
    {
        return microtime(true);
    }

    /**
     * @param int $milliseconds
     * @return void
     */
    protected function pauseMilliseconds(int $milliseconds): void
    {
        if ($milliseconds > 0) {
            usleep($milliseconds * 1000);
        }
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Internals
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * @param string $workspaceKey
     * @param string|null $poolName
     * @param array<string, string> $environment
     * @return array<string, mixed>|null null when the service has no room
     * @throws SandboxRunnerException
     */
    protected function requestCreate(string $workspaceKey, ?string $poolName, array $environment): ?array
    {
        $sandboxServiceSettings = $this->getSettings();
        $waitSeconds = $sandboxServiceSettings->getEffectiveWaitSeconds();
        $body = ['workspaceKey' => $workspaceKey, 'waitSeconds' => $waitSeconds];
        $servicePool = $this->resolveServicePool($poolName);
        if ($servicePool !== null) {
            $body['pool'] = $servicePool;
        }
        if ($environment !== []) {
            $body['env'] = $environment;
        }
        if ($sandboxServiceSettings->tokenTtlSeconds !== null) {
            $body['tokenTtlSeconds'] = $sandboxServiceSettings->tokenTtlSeconds;
        }
        // a create is safe to repeat (a live sandbox of the key is answered as created: false): a broker that has not
        // polled its runners yet (503 UNAVAILABLE + Retry-After) or an open outcome is asked again over the outage window
        $failuresInARow = 0;
        $outageStartedAt = null;
        while (true) {
            try {
                return $this->requestControlJson('POST', SandboxServiceContract::ROUTE_SANDBOXES, [RequestOptions::JSON => $body], $waitSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS);
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($sandboxRunnerException->isNoCapacity()) {
                    return null;
                }
                if (!in_array($sandboxRunnerException->runnerErrorCode, static::FOLLOW_RETRY_CODES, true)) {
                    throw $sandboxRunnerException;
                }
                $failuresInARow++;
                $outageStartedAt ??= $this->readClockSeconds();
                if ($this->hasFollowOutageLasted($failuresInARow, $outageStartedAt)) {
                    throw $sandboxRunnerException;
                }
                $retryAfterSeconds = (int)($sandboxRunnerException->runnerErrorBody['retryAfterSeconds'] ?? 0);
                $this->pauseMilliseconds($retryAfterSeconds > 0
                    ? min(10, $retryAfterSeconds) * 1000
                    : min(4000, static::FOLLOW_RETRY_PAUSE_MILLISECONDS * (2 ** min(4, $failuresInARow - 1))));
            }
        }
    }

    /**
     * The restore right after a create. The edge may not reach the fresh pod at once (a new pod's first connections
     * are dropped for a moment): an answer that says nothing was sent (UNREACHABLE, the edge's UNAVAILABLE) is repeated
     * with a growing pause; any other failure is the caller's ({@see restoreOrAttach()}).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param array<string, mixed> $restoreBody
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function requestRestore(SandboxRunnerHandle $runnerHandle, array $restoreBody): array
    {
        $pausesMilliseconds = static::FRESH_POD_RETRY_PAUSES_MILLISECONDS;
        while (true) {
            try {
                return $this->decodeJsonObject($this->requestData($runnerHandle, 'POST', '/restore', [RequestOptions::JSON => $restoreBody], static::RESTORE_CALL_TIMEOUT_SECONDS), 'the sandbox service');
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($pausesMilliseconds === [] || !in_array($sandboxRunnerException->runnerErrorCode, static::NOT_FORWARDED_CODES, true)) {
                    throw $sandboxRunnerException;
                }
                $this->pauseMilliseconds((int)array_shift($pausesMilliseconds));
            }
        }
    }

    /**
     * The pool to create in: a named pool of the workspace's rules, else the setting's pool, else the tenant's default.
     *
     * @param string|null $poolName
     * @return string|null
     */
    protected function resolveServicePool(?string $poolName): ?string
    {
        if ($poolName !== null && $poolName !== '' && $poolName !== SandboxRunnerPool::DEFAULT_POOL_NAME) {
            return $poolName;
        }
        return $this->getSettings()->pool;
    }

    /**
     * @param array<string, mixed> $answer a create answer or a list entry
     * @param string|null $poolName
     * @return SandboxRunnerHandle
     * @throws SandboxRunnerException
     */
    protected function buildHandleOfAnswer(array $answer, ?string $poolName): SandboxRunnerHandle
    {
        $sandboxId = (string)($answer['sandboxId'] ?? '');
        if ($sandboxId === '') {
            throw SandboxRunnerException::fromRunner(200, 'INVALID_ANSWER', 'the sandbox answer carries no sandboxId');
        }
        $url = is_string($answer['url'] ?? null) && $answer['url'] !== '' ? $this->resolveUrl($answer['url']) : $this->buildControlUrl($this->buildSandboxPath($sandboxId));
        $token = is_string($answer['token'] ?? null) && $answer['token'] !== '' ? $answer['token'] : null;
        $pool = is_string($answer['pool'] ?? null) && $answer['pool'] !== '' ? $answer['pool'] : ($poolName ?? SandboxRunnerPool::DEFAULT_POOL_NAME);
        return SandboxRunnerHandle::forServiceSandbox($url, $sandboxId, $token, static::parseMoment($answer['tokenExpiresAt'] ?? null), $pool);
    }

    /**
     * @param string $sandboxId
     * @return void
     */
    protected function releaseSandboxQuietly(string $sandboxId): void
    {
        if ($sandboxId === '') {
            return;
        }
        try {
            $this->requestControlJson('DELETE', $this->buildSandboxPath($sandboxId), [], static::DEFAULT_CALL_TIMEOUT_SECONDS);
        } catch (SandboxRunnerException) {
            // gone already, or the service releases it at its idle timeout
        }
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function readExecView(SandboxRunnerHandle $runnerHandle, string $execId): array
    {
        return $this->decodeJsonObject($this->requestData($runnerHandle, 'GET', '/execs/' . rawurlencode($execId), [], static::DEFAULT_CALL_TIMEOUT_SECONDS), 'the sandbox service');
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $execId
     * @return array<string, mixed> the exec result of a finished command
     * @throws SandboxRunnerException
     */
    protected function readFinishedExecResult(SandboxRunnerHandle $runnerHandle, string $execId): array
    {
        $execView = $this->readExecView($runnerHandle, $execId);
        if (!is_array($execView['result'] ?? null)) {
            throw SandboxRunnerException::fromRunner(200, 'INVALID_ANSWER', 'the command ' . $execId . ' ended without a result');
        }
        return static::buildExecResult($execView['result'], $execId);
    }

    /**
     * @param array<string, mixed> $result the service's exec result (today's runner exec result)
     * @param string $execId
     * @return array<string, mixed>
     */
    public static function buildExecResult(array $result, string $execId): array
    {
        $result['execId'] = $execId;
        return $result;
    }

    /**
     * The runner's job view (`{jobId, state, exitCode, timedOut, durationMs, stdout, stderr, spillPath?, quota?,
     * memory?}`) of a service exec view (`{execId, state, background, startedAt, result?}`).
     *
     * @param array<string, mixed> $execView
     * @param string $jobId
     * @return array<string, mixed>
     */
    public static function buildJobView(array $execView, string $jobId): array
    {
        $state = is_string($execView['state'] ?? null) ? $execView['state'] : 'running';
        $result = is_array($execView['result'] ?? null) ? $execView['result'] : null;
        if ($result !== null) {
            $jobView = $result;
            $status = (string)($result['status'] ?? 'OK');
            $jobView['state'] = static::JOB_STATES_BY_RESULT_STATUS[$status] ?? (in_array($state, static::JOB_STATES, true) && $state !== 'running' ? $state : 'exited');
        } else {
            $jobView = $execView;
            unset($jobView['execId'], $jobView['background']);
            $jobView['state'] = in_array($state, static::JOB_STATES, true) ? $state : (static::isFinishedView($execView) ? 'exited' : 'running');
        }
        $jobView['jobId'] = $jobId;
        return $jobView;
    }

    /**
     * @param array<string, mixed> $execView
     * @return bool whether the command ended (`state` finished, or a job state other than running)
     */
    protected static function isFinishedView(array $execView): bool
    {
        $state = (string)($execView['state'] ?? 'running');
        return $state === 'finished' || ($state !== 'running' && in_array($state, static::JOB_STATES, true));
    }

    /**
     * @param string $execId
     * @param array<string, mixed> $event a request event
     * @return bool whether `continue` answered every request of the event already
     */
    protected function isAnsweredRequestEvent(string $execId, array $event): bool
    {
        $answeredRequestIds = $this->answeredRequestIdsByExecId[$execId] ?? [];
        $requests = array_filter((array)($event['requests'] ?? []), 'is_array');
        if ($answeredRequestIds === [] || $requests === []) {
            return false;
        }
        foreach ($requests as $request) {
            if (!isset($answeredRequestIds[(string)($request['requestId'] ?? '')])) {
                return false;
            }
        }
        return true;
    }

    /**
     * @param array<string, mixed> $event a stdout or stderr line
     * @return string
     */
    protected static function decodeEventData(array $event): string
    {
        if (is_string($event['data'] ?? null)) {
            return $event['data'];
        }
        if (is_string($event['dataBase64'] ?? null)) {
            return (string)base64_decode($event['dataBase64'], true);
        }
        return '';
    }

    /**
     * @param mixed $moment RFC 3339 text or unix seconds
     * @return int|null
     */
    public static function parseMoment(mixed $moment): ?int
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

    /**
     * One data-plane call of the sandbox: the token is refreshed first when it expires soon, and once more when the
     * answer is TOKEN_EXPIRED or TOKEN_INVALID (a signing key rotated away: the API key fetches a valid token; a revoked
     * generation answers the second call the same and is thrown). `429 RATE_LIMITED` (refused by the edge before it
     * forwards) is waited for by its `retryAfterSeconds` and repeated, at most {@see RATE_LIMIT_MAX_WAIT_SECONDS} in all.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $method
     * @param string $subPath below the sandbox's url, e.g. `/execs`
     * @param array<string, mixed> $options
     * @param int|float $timeoutSeconds
     * @return ResponseInterface
     * @throws SandboxRunnerException
     */
    protected function requestData(SandboxRunnerHandle $runnerHandle, string $method, string $subPath, array $options, int|float $timeoutSeconds): ResponseInterface
    {
        if ($runnerHandle->isTokenExpiring(static::TOKEN_REFRESH_MARGIN_SECONDS)) {
            $this->refreshToken($runnerHandle);
        }
        $hasRefreshed = false;
        $rateLimitWaitedSeconds = 0;
        while (true) {
            $requestOptions = $options;
            $requestOptions[RequestOptions::HEADERS] = ($options[RequestOptions::HEADERS] ?? []) + ['Authorization' => 'Bearer ' . $runnerHandle->token] + $this->getSettings()->extraHeaders;
            try {
                return $this->sendRequest($this->getHttpClient(), $method, $runnerHandle->url . $subPath, $requestOptions, $timeoutSeconds, 'the sandbox service');
            } catch (SandboxRunnerException $sandboxRunnerException) {
                $errorCode = $sandboxRunnerException->runnerErrorCode;
                if (!$hasRefreshed && ($errorCode === SandboxRunnerException::TOKEN_EXPIRED || $errorCode === SandboxRunnerException::TOKEN_INVALID)) {
                    $hasRefreshed = true;
                    $this->refreshToken($runnerHandle);
                    continue;
                }
                if ($errorCode === SandboxRunnerException::RATE_LIMITED) {
                    $retryAfterSeconds = max(1, (int)($sandboxRunnerException->runnerErrorBody['retryAfterSeconds'] ?? 1));
                    if ($rateLimitWaitedSeconds + $retryAfterSeconds <= static::RATE_LIMIT_MAX_WAIT_SECONDS) {
                        $rateLimitWaitedSeconds += $retryAfterSeconds;
                        $this->pauseMilliseconds($retryAfterSeconds * 1000);
                        continue;
                    }
                }
                throw $sandboxRunnerException;
            }
        }
    }

    /**
     * One control-plane call with the API key; a call that never connected is repeated once.
     *
     * @param string $method
     * @param string $path e.g. `/v1/sandboxes`
     * @param array<string, mixed> $options
     * @param int|float $timeoutSeconds
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function requestControlJson(string $method, string $path, array $options, int|float $timeoutSeconds): array
    {
        $sandboxServiceSettings = $this->getSettings();
        $missingSettings = $sandboxServiceSettings->findMissingSettings();
        if ($missingSettings !== []) {
            throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::UNREACHABLE, 'the sandbox service is not configured: ' . implode(', ', $missingSettings));
        }
        $options[RequestOptions::HEADERS] = ($options[RequestOptions::HEADERS] ?? []) + [SandboxServiceContract::API_KEY_HEADER => $sandboxServiceSettings->apiKey] + $sandboxServiceSettings->extraHeaders;
        $hasRepeated = false;
        while (true) {
            try {
                return $this->decodeJsonObject($this->sendRequest($this->getHttpClient(), $method, $this->buildControlUrl($path), $options, $timeoutSeconds, 'the sandbox service'), 'the sandbox service');
            } catch (SandboxRunnerException $sandboxRunnerException) {
                if ($hasRepeated || $sandboxRunnerException->runnerErrorCode !== SandboxRunnerException::UNREACHABLE) {
                    throw $sandboxRunnerException;
                }
                $hasRepeated = true;
                $this->pauseMilliseconds(static::FOLLOW_RETRY_PAUSE_MILLISECONDS);
            }
        }
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $read processes, events, history, disk
     * @param int|null $limit
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function requestInspect(SandboxRunnerHandle $runnerHandle, string $read, ?int $limit): array
    {
        $options = $limit !== null ? [RequestOptions::QUERY => ['limit' => $limit]] : [];
        return $this->requestControlJson('GET', $this->buildSandboxPath($runnerHandle->sandboxId, $read), $options, static::ADMINISTRATION_CALL_TIMEOUT_SECONDS);
    }

    /**
     * @param string $sandboxId
     * @param string|null $call
     * @return string
     */
    protected function buildSandboxPath(string $sandboxId, ?string $call = null): string
    {
        return SandboxServiceContract::ROUTE_SANDBOXES . '/' . rawurlencode($sandboxId) . ($call !== null ? '/' . $call : '');
    }

    /**
     * @param string $path
     * @return string
     */
    protected function buildControlUrl(string $path): string
    {
        return $this->getSettings()->url . $path;
    }

    /**
     * An absolute URL as it is; a path (`/v1/sandboxes/…`) below the control-plane URL.
     *
     * @param string $url
     * @return string
     */
    protected function resolveUrl(string $url): string
    {
        return preg_match('#^https?://#i', $url) === 1 ? $url : $this->buildControlUrl('/' . ltrim($url, '/'));
    }
}
