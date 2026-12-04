<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryListing;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDiskUsage;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerExecRecord;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerProcess;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerSessionEvent;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerSessionList;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerClaim;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerPool;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxDirectRunnerTransportService;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxHttpTransportService;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxServiceRunnerTransportService;
use DDD\Infrastructure\Libs\Config;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;
use GuzzleHttp\Client;
use GuzzleHttp\Exception\GuzzleException;

/**
 * The one entry to the sandbox runners. Two transports ({@see SandboxRunnerTransport}), chosen by
 * `AI.Sandbox.runner.transport` (env AGENT_SANDBOX_RUNNER_TRANSPORT) for new sessions and per session by its handle:
 *
 * - `direct` (default, the transport of 0.6): the runner pods behind a headless Service. {@see resolveRunnerAddresses()}
 *   answers one address per pod, a session is claimed on one of them (`claimSession()`), every later call goes there.
 * - `service`: the sandbox service API v1. `createSandbox()` creates and restores a sandbox in one step and answers its
 *   handle (data-plane URL and token); the service picks the pod.
 *
 * Every call of a session takes the session's {@see SandboxRunnerHandle} and goes to the transport the handle names, so
 * a session claimed before the setting changed keeps working until it ends. Every method answers the decoded JSON of a
 * 2xx answer or throws {@see SandboxRunnerException} with the status and error code (status 0: no answer). Retries of
 * the direct transport: none ("the caller decides"); of the service transport: see that class.
 */
class SandboxRunnerClientService extends Service
{
    /** @var float Seconds to open a connection to a runner pod */
    public const float CONNECT_TIMEOUT_SECONDS = SandboxHttpTransportService::CONNECT_TIMEOUT_SECONDS;

    /** @var int Seconds a call may take beyond the command's own timeout (runner bookkeeping, the kill grace) */
    public const int CALL_TIMEOUT_MARGIN_SECONDS = SandboxHttpTransportService::CALL_TIMEOUT_MARGIN_SECONDS;

    /** @var int Seconds for calls without a command (claim, files, manifest, release) */
    public const int DEFAULT_CALL_TIMEOUT_SECONDS = SandboxHttpTransportService::DEFAULT_CALL_TIMEOUT_SECONDS;

    /** @var int Seconds for an administration read */
    public const int ADMINISTRATION_CALL_TIMEOUT_SECONDS = SandboxHttpTransportService::ADMINISTRATION_CALL_TIMEOUT_SECONDS;

    /** @var int The commands a runner keeps per session (its ring buffer) */
    public const int MAX_RECENT_EXECS = SandboxHttpTransportService::MAX_RECENT_EXECS;

    /** @var int The events a runner keeps per session (its ring buffer) */
    public const int MAX_SESSION_EVENTS = SandboxHttpTransportService::MAX_SESSION_EVENTS;

    /** @var string[] The env variable of a setting when the configuration names none (a host's runner.php of 0.6
     * replaces the module's file whole and lacks the keys of the service transport), by setting name */
    public const array DEFAULT_ENV_NAMES = [
        'transport' => 'AGENT_SANDBOX_RUNNER_TRANSPORT',
        'service.url' => 'AGENT_SANDBOX_SERVICE_URL',
        'service.apiKey' => 'AGENT_SANDBOX_SERVICE_API_KEY',
        'service.pool' => 'AGENT_SANDBOX_SERVICE_POOL',
        'service.extraHeaders' => 'AGENT_SANDBOX_SERVICE_EXTRA_HEADERS',
        'service.waitSeconds' => 'AGENT_SANDBOX_SERVICE_WAIT_SECONDS',
        'service.tokenTtlSeconds' => 'AGENT_SANDBOX_SERVICE_TOKEN_TTL_SECONDS',
    ];

    /** @var SandboxRunnerTransport[] transports set for this instance (tests, a host's own), by transport name */
    protected array $transportsByName = [];

    // ---------------------------------------------------------------------------------------------------------------
    // Transport choice
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * The transport new sessions are claimed over: `AI.Sandbox.runner.transport`, replaced by its env variable.
     *
     * @return string direct or service
     */
    public function getTransportName(): string
    {
        $transportName = strtolower(trim((string)(static::readSettingWithEnvOverride('transport') ?? SandboxRunnerHandle::TRANSPORT_DIRECT)));
        return in_array($transportName, SandboxRunnerHandle::TRANSPORTS, true) ? $transportName : SandboxRunnerHandle::TRANSPORT_DIRECT;
    }

    public function isServiceTransport(): bool
    {
        return $this->getTransportName() === SandboxRunnerHandle::TRANSPORT_SERVICE;
    }

    /**
     * @param string|null $transportName null = the configured transport
     * @return SandboxRunnerTransport
     */
    public function getTransport(?string $transportName = null): SandboxRunnerTransport
    {
        $transportName ??= $this->getTransportName();
        if (isset($this->transportsByName[$transportName])) {
            return $this->transportsByName[$transportName];
        }
        return $transportName === SandboxRunnerHandle::TRANSPORT_SERVICE ? $this->getServiceTransport() : $this->getDirectTransport();
    }

    /**
     * Uses the given transport for its name (tests with a mock HTTP client; a host's own transport).
     *
     * @param SandboxRunnerTransport $sandboxRunnerTransport
     * @return void
     */
    public function useTransport(SandboxRunnerTransport $sandboxRunnerTransport): void
    {
        $this->transportsByName[$sandboxRunnerTransport->getTransportName()] = $sandboxRunnerTransport;
    }

    /**
     * @return SandboxDirectRunnerTransportService
     */
    public function getDirectTransport(): SandboxDirectRunnerTransportService
    {
        $sandboxRunnerTransport = $this->transportsByName[SandboxRunnerHandle::TRANSPORT_DIRECT] ?? null;
        if ($sandboxRunnerTransport instanceof SandboxDirectRunnerTransportService) {
            return $sandboxRunnerTransport;
        }
        /** @var SandboxDirectRunnerTransportService $sandboxDirectRunnerTransportService */
        $sandboxDirectRunnerTransportService = DDDService::instance()->getService(SandboxDirectRunnerTransportService::class);
        return $sandboxDirectRunnerTransportService;
    }

    /**
     * @return SandboxServiceRunnerTransportService
     */
    public function getServiceTransport(): SandboxServiceRunnerTransportService
    {
        $sandboxRunnerTransport = $this->transportsByName[SandboxRunnerHandle::TRANSPORT_SERVICE] ?? null;
        if ($sandboxRunnerTransport instanceof SandboxServiceRunnerTransportService) {
            return $sandboxRunnerTransport;
        }
        /** @var SandboxServiceRunnerTransportService $sandboxServiceRunnerTransportService */
        $sandboxServiceRunnerTransportService = DDDService::instance()->getService(SandboxServiceRunnerTransportService::class);
        return $sandboxServiceRunnerTransportService;
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Claim: direct (pod by pod) and service (one create)
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * Direct: the address of every runner pod (A records of the headless Service), in random order so claims spread.
     *
     * @param string|null $poolName a pool of `AI.Sandbox.runner.pools`; null = the default pool
     * @return string[] `ip:port`
     * @throws SandboxRunnerException when the name resolves to nothing
     */
    public function resolveRunnerAddresses(?string $poolName = null): array
    {
        $runnerPool = $this->getRunnerPool($poolName);
        $runnerPort = $runnerPool->port;
        if ($runnerPool->host === '') {
            throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::UNREACHABLE, 'no runner host is configured (AI.Sandbox.runner.host, AGENT_SANDBOX_RUNNER_HOST)');
        }
        $ipAddresses = filter_var($runnerPool->host, FILTER_VALIDATE_IP) !== false ? [$runnerPool->host] : gethostbynamel($runnerPool->host);
        if ($ipAddresses === false || $ipAddresses === []) {
            throw SandboxRunnerException::fromRunner(0, SandboxRunnerException::UNREACHABLE, 'the runner Service resolves to no pod');
        }
        shuffle($ipAddresses);
        $runnerAddresses = [];
        foreach ($ipAddresses as $ipAddress) {
            $runnerAddresses[] = $ipAddress . ':' . $runnerPort;
        }
        return $runnerAddresses;
    }

    /**
     * Direct: POST /v1/sessions on one pod: binds the runner to the workspace and a fresh uid.
     *
     * @param string $runnerAddress
     * @param string $workspaceKey
     * @param array<string, string> $environment variables of every shell of the session
     * @param array<int, array{path: string, contentBase64: string, mode?: string, mtime?: string}> $inlineFiles
     * @return array{sessionId: string, uid: int, workspace: string, restoredFiles: int}
     * @throws SandboxRunnerException
     */
    public function claimSession(string $runnerAddress, string $workspaceKey, array $environment, array $inlineFiles): array
    {
        return $this->getDirectTransport()->claimSession($runnerAddress, $workspaceKey, $environment, $inlineFiles);
    }

    /**
     * Direct: POST /v1/sessions in drive mode (runner/README.md › "Protocol (drive mode)").
     *
     * @param string $runnerAddress
     * @param string $workspaceKey
     * @param array<string, string> $environment
     * @param array<string, mixed> $driveBlock
     * @return array<string, mixed> the claim answer (sessionId, uid, workspace, mode, transfer, drive)
     * @throws SandboxRunnerException
     */
    public function claimDriveSession(string $runnerAddress, string $workspaceKey, array $environment, array $driveBlock): array
    {
        return $this->getDirectTransport()->claimDriveSession($runnerAddress, $workspaceKey, $environment, $driveBlock);
    }

    /**
     * Service: creates a sandbox and restores it (inline files, or the drive block of a live store).
     *
     * @param string $workspaceKey
     * @param string|null $poolName
     * @param array<string, string> $environment
     * @param array<int, array<string, string>> $inlineFiles
     * @param array<string, mixed>|null $driveBlock
     * @return SandboxRunnerClaim|null null when the service has no room (capacity or the tenant's quota)
     * @throws SandboxRunnerException
     */
    public function createSandbox(string $workspaceKey, ?string $poolName, array $environment, array $inlineFiles, ?array $driveBlock = null): ?SandboxRunnerClaim
    {
        return $this->getServiceTransport()->createSandbox($workspaceKey, $poolName, $environment, $inlineFiles, $driveBlock);
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Calls of a session (by handle, over the handle's transport)
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * One drive call of a session in drive mode: status, stage, upload, commit, pull, materialize, resolve.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $method GET or POST
     * @param string $driveCall
     * @param array<string, mixed>|null $body
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function callDrive(SandboxRunnerHandle $runnerHandle, string $method, string $driveCall, ?array $body = null): array
    {
        return $this->getTransport($runnerHandle->transport)->callDrive($runnerHandle, $method, $driveCall, $body);
    }

    /**
     * The answers to the drive requests of a paused exec (the in-session `drive` CLI); answers the exec result (final,
     * or DRIVE_REQUESTS again).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param int|string $execReference `seq` (direct) or `execId` (service) of the paused answer
     * @param array<int, array<string, mixed>> $responses
     * @param int $timeoutSeconds the command's timeout
     * @param callable(string, string): void|null $outputListener live output (service only)
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function continueExec(SandboxRunnerHandle $runnerHandle, int|string $execReference, array $responses, int $timeoutSeconds, ?callable $outputListener = null): array
    {
        return $this->getTransport($runnerHandle->transport)->continueExec($runnerHandle, $execReference, $responses, $timeoutSeconds, $outputListener);
    }

    /**
     * Runs a command: the exec result (foreground) or `{jobId, state}` (background).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $command
     * @param string $shellName
     * @param string|null $cwd relative to /workspace or absolute
     * @param int $timeoutSeconds
     * @param bool $background
     * @param callable(string, string): void|null $outputListener live output (service only)
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array
    {
        return $this->getTransport($runnerHandle->transport)->execute($runnerHandle, $command, $shellName, $cwd, $timeoutSeconds, $background, $outputListener);
    }

    /**
     * The view of a background job (or kills it first).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $jobId
     * @param bool $kill
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function readJob(SandboxRunnerHandle $runnerHandle, string $jobId, bool $kill): array
    {
        return $this->getTransport($runnerHandle->transport)->readJob($runnerHandle, $jobId, $kill);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @return string the bytes
     * @throws SandboxRunnerException
     */
    public function readFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath): string
    {
        return $this->getTransport($runnerHandle->transport)->readFileBytes($runnerHandle, $relativePath, static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    /**
     * The bytes of one file with a time limit of the caller (the texts of a changed file).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @param int $timeoutSeconds
     * @return string
     * @throws SandboxRunnerException FILE_NOT_FOUND without such a file
     */
    public function readFileBytesWithin(SandboxRunnerHandle $runnerHandle, string $relativePath, int $timeoutSeconds): string
    {
        return $this->getTransport($runnerHandle->transport)->readFileBytes($runnerHandle, $relativePath, max(1, $timeoutSeconds));
    }

    /**
     * The bytes of a blob the runner's drive cache holds.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $sha256
     * @param int $timeoutSeconds
     * @return string
     * @throws SandboxRunnerException BLOB_NOT_FOUND
     */
    public function readDriveBlobBytes(SandboxRunnerHandle $runnerHandle, string $sha256, int $timeoutSeconds = self::DEFAULT_CALL_TIMEOUT_SECONDS): string
    {
        return $this->getTransport($runnerHandle->transport)->readDriveBlobBytes($runnerHandle, $sha256, max(1, $timeoutSeconds));
    }

    /**
     * Writes the file, creating its parents.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @param string $bytes
     * @param string|null $mode octal, e.g. 0644
     * @param string|null $mtime RFC 3339
     * @return array{path: string, size: int, sha256: string}
     * @throws SandboxRunnerException
     */
    public function writeFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, string $bytes, ?string $mode = null, ?string $mtime = null): array
    {
        return $this->getTransport($runnerHandle->transport)->writeFileBytes($runnerHandle, $relativePath, $bytes, $mode, $mtime);
    }

    /**
     * Every regular file of the workspace with its sha256.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function readManifest(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->getTransport($runnerHandle->transport)->readManifest($runnerHandle);
    }

    /**
     * Kills every process of the session, wipes it, frees the runner.
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function releaseSession(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->getTransport($runnerHandle->transport)->releaseSession($runnerHandle);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return SandboxRunnerProcess[]
     * @throws SandboxRunnerException
     */
    public function findProcesses(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->getTransport($runnerHandle->transport)->findProcesses($runnerHandle);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param int $limit 1 … 100
     * @return SandboxRunnerExecRecord[]
     * @throws SandboxRunnerException
     */
    public function findRecentExecs(SandboxRunnerHandle $runnerHandle, int $limit = self::MAX_RECENT_EXECS): array
    {
        return $this->getTransport($runnerHandle->transport)->findRecentExecs($runnerHandle, $limit);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param int $limit 1 … 200
     * @return SandboxRunnerSessionEvent[]
     * @throws SandboxRunnerException
     */
    public function findSessionEvents(SandboxRunnerHandle $runnerHandle, int $limit = self::MAX_SESSION_EVENTS): array
    {
        return $this->getTransport($runnerHandle->transport)->findSessionEvents($runnerHandle, $limit);
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @return SandboxRunnerDiskUsage
     * @throws SandboxRunnerException
     */
    public function readDiskUsage(SandboxRunnerHandle $runnerHandle): SandboxRunnerDiskUsage
    {
        return $this->getTransport($runnerHandle->transport)->readDiskUsage($runnerHandle);
    }

    /**
     * One directory of the workspace (empty path: the root).
     *
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $relativePath
     * @return SandboxRunnerDirectoryListing
     * @throws SandboxRunnerException
     */
    public function listDirectory(SandboxRunnerHandle $runnerHandle, string $relativePath): SandboxRunnerDirectoryListing
    {
        return $this->getTransport($runnerHandle->transport)->listDirectory($runnerHandle, $relativePath);
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Direct: per-pod reads
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * Direct: GET /v1/sessions of one runner pod. Admin reads never count as activity of the session.
     *
     * @param string $runnerAddress
     * @return SandboxRunnerSessionList
     * @throws SandboxRunnerException
     */
    public function listRunnerSessions(string $runnerAddress): SandboxRunnerSessionList
    {
        return $this->getDirectTransport()->listRunnerSessions($runnerAddress);
    }

    /**
     * Direct: GET /healthz of one runner pod.
     *
     * @param string $runnerAddress
     * @return SandboxRunnerHealth
     * @throws SandboxRunnerException|GuzzleException
     */
    public function readHealth(string $runnerAddress): SandboxRunnerHealth
    {
        return $this->getDirectTransport()->readHealth($runnerAddress);
    }

    /**
     * Direct: uses the given HTTP client for one address (tests); null goes back to the default client.
     *
     * @param string $runnerAddress
     * @param Client|null $client
     * @return void
     */
    public function setClientForAddress(string $runnerAddress, ?Client $client): void
    {
        $this->getDirectTransport()->setClientForAddress($runnerAddress, $client);
    }

    // ---------------------------------------------------------------------------------------------------------------
    // Settings
    // ---------------------------------------------------------------------------------------------------------------

    /**
     * Direct: the runner pool of a name: `AI.Sandbox.runner.pools.<name>` ({host, port}); null or an unknown name = the
     * default pool (`AI.Sandbox.runner.host` / `.port`).
     *
     * @param string|null $poolName
     * @return SandboxRunnerPool
     */
    public function getRunnerPool(?string $poolName = null): SandboxRunnerPool
    {
        $runnerPool = new SandboxRunnerPool();
        $runnerPool->name = SandboxRunnerPool::DEFAULT_POOL_NAME;
        $runnerPool->host = trim((string)(static::readSettingWithEnvOverride('host') ?? ''));
        $runnerPool->port = (int)(static::readSettingWithEnvOverride('port') ?? 8080);
        if ($poolName === null || $poolName === SandboxRunnerPool::DEFAULT_POOL_NAME) {
            return $runnerPool;
        }
        $configuredPools = Config::get('AI.Sandbox.runner.pools');
        $configuredPool = is_array($configuredPools) ? ($configuredPools[$poolName] ?? null) : null;
        if (!is_array($configuredPool) || trim((string)($configuredPool['host'] ?? '')) === '') {
            return $runnerPool;
        }
        $runnerPool->name = $poolName;
        $runnerPool->host = trim((string)$configuredPool['host']);
        $runnerPool->port = (int)($configuredPool['port'] ?? $runnerPool->port);
        return $runnerPool;
    }

    /**
     * Whether the sandbox may be used: `AI.Sandbox.runner.enabled`, replaced by its env variable (`enabledEnv`,
     * AGENT_SANDBOX_ENABLED) when that is set.
     *
     * @return bool
     */
    public function isSandboxEnabled(): bool
    {
        return (bool)static::readSettingWithEnvOverride('enabled');
    }

    /**
     * A setting of `AI.Sandbox.runner`, replaced by the env variable `<name>Env` names when that variable is set.
     *
     * @param string $settingName enabled, host, port, transport, or a dotted name below it (`service.url`)
     * @return bool|int|float|string|null
     */
    public static function readSettingWithEnvOverride(string $settingName): bool|int|float|string|null
    {
        $envVariableName = static::findEnvNameOfSetting($settingName);
        if (is_string($envVariableName) && $envVariableName !== '') {
            $envValue = Config::getEnv($envVariableName);
            if ($envValue !== null && $envValue !== '') {
                return $envValue;
            }
        }
        $configuredValue = Config::get('AI.Sandbox.runner.' . $settingName);
        return is_scalar($configuredValue) ? $configuredValue : null;
    }

    /**
     * The env variable that replaces a setting: `<name>Env` of the configuration, else {@see DEFAULT_ENV_NAMES}.
     *
     * @param string $settingName
     * @return string|null
     */
    public static function findEnvNameOfSetting(string $settingName): ?string
    {
        $envVariableName = Config::get('AI.Sandbox.runner.' . $settingName . 'Env');
        if (is_string($envVariableName) && $envVariableName !== '') {
            return $envVariableName;
        }
        return static::DEFAULT_ENV_NAMES[$settingName] ?? null;
    }

    /**
     * Whether the request reached the runner before it failed. Kept for callers of 0.6.
     *
     * @param GuzzleException $guzzleException
     * @return bool
     */
    public static function wasConnected(GuzzleException $guzzleException): bool
    {
        return SandboxHttpTransportService::wasConnected($guzzleException);
    }
}
