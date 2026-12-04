<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryListing;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDiskUsage;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerExecRecord;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerProcess;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerSessionEvent;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerSessionList;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerAnswerReader;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerTransport;
use GuzzleHttp\Client;
use GuzzleHttp\RequestOptions;
use Psr\Http\Message\ResponseInterface;

/**
 * Transport `direct`: the HTTP calls of the runner contract (runner/README.md of this package) against ONE runner pod.
 * The pods sit behind a headless Service; a session is claimed on one of them and every later call of the session goes
 * to the same address (the handle's `url`). This is the transport of 0.6, unchanged in behaviour.
 *
 * Nothing here retries; the caller decides (next pod, claim again).
 */
class SandboxDirectRunnerTransportService extends SandboxHttpTransportService implements SandboxRunnerTransport
{
    /** @var Client[] by address */
    protected array $clientsByAddress = [];

    public function getTransportName(): string
    {
        return SandboxRunnerHandle::TRANSPORT_DIRECT;
    }

    /**
     * POST /v1/sessions: binds the runner to the workspace and a fresh uid.
     *
     * @param string $runnerAddress `ip:port`
     * @param string $workspaceKey
     * @param array<string, string> $environment
     * @param array<int, array{path: string, contentBase64: string, mode?: string, mtime?: string}> $inlineFiles
     * @return array{sessionId: string, uid: int, workspace: string, restoredFiles: int}
     * @throws SandboxRunnerException
     */
    public function claimSession(string $runnerAddress, string $workspaceKey, array $environment, array $inlineFiles): array
    {
        $body = ['workspaceKey' => $workspaceKey];
        if ($environment !== []) {
            $body['env'] = $environment;
        }
        if ($inlineFiles !== []) {
            $body['files'] = $inlineFiles;
        }
        return $this->requestJson($runnerAddress, 'POST', '/v1/sessions', [RequestOptions::JSON => $body], static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    /**
     * POST /v1/sessions in drive mode (runner/README.md › "Protocol (drive mode)").
     *
     * @param string $runnerAddress
     * @param string $workspaceKey
     * @param array<string, string> $environment
     * @param array<string, mixed> $driveBlock
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    public function claimDriveSession(string $runnerAddress, string $workspaceKey, array $environment, array $driveBlock): array
    {
        $body = ['workspaceKey' => $workspaceKey, 'mode' => 'drive', 'drive' => $driveBlock];
        if ($environment !== []) {
            $body['env'] = $environment;
        }
        return $this->requestJson($runnerAddress, 'POST', '/v1/sessions', [RequestOptions::JSON => $body], static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    public function callDrive(SandboxRunnerHandle $runnerHandle, string $method, string $driveCall, ?array $body = null): array
    {
        $options = $body !== null ? [RequestOptions::JSON => (object)$body] : [];
        return $this->requestJson($runnerHandle->getAddress(), $method, $this->buildSessionPath($runnerHandle, 'drive/' . rawurlencode($driveCall)), $options, static::DEFAULT_CALL_TIMEOUT_SECONDS * 3);
    }

    public function continueExec(SandboxRunnerHandle $runnerHandle, int|string $execReference, array $responses, int $timeoutSeconds, ?callable $outputListener = null): array
    {
        return $this->requestJson(
            $runnerHandle->getAddress(),
            'POST',
            $this->buildSessionPath($runnerHandle, 'execs/' . rawurlencode((string)$execReference) . '/continue'),
            [RequestOptions::JSON => ['responses' => $responses]],
            $timeoutSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS
        );
    }

    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array
    {
        $body = ['command' => $command, 'shell' => $shellName, 'timeoutSeconds' => $timeoutSeconds];
        if ($cwd !== null && $cwd !== '') {
            $body['cwd'] = $cwd;
        }
        if ($background) {
            $body['background'] = true;
        }
        $callTimeoutSeconds = $background ? static::DEFAULT_CALL_TIMEOUT_SECONDS : $timeoutSeconds + static::CALL_TIMEOUT_MARGIN_SECONDS;
        return $this->requestJson($runnerHandle->getAddress(), 'POST', $this->buildSessionPath($runnerHandle, 'exec'), [RequestOptions::JSON => $body], $callTimeoutSeconds);
    }

    public function readJob(SandboxRunnerHandle $runnerHandle, string $jobId, bool $kill): array
    {
        return $this->requestJson(
            $runnerHandle->getAddress(),
            $kill ? 'DELETE' : 'GET',
            $this->buildSessionPath($runnerHandle, 'jobs/' . rawurlencode($jobId)),
            [],
            static::DEFAULT_CALL_TIMEOUT_SECONDS
        );
    }

    public function readFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, int $timeoutSeconds): string
    {
        $response = $this->request($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'files/' . static::encodePath($relativePath)), [], max(1, $timeoutSeconds));
        return (string)$response->getBody();
    }

    public function readDriveBlobBytes(SandboxRunnerHandle $runnerHandle, string $sha256, int $timeoutSeconds): string
    {
        $response = $this->request($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'drive/blobs/' . rawurlencode($sha256)), [], max(1, $timeoutSeconds));
        return (string)$response->getBody();
    }

    public function writeFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, string $bytes, ?string $mode = null, ?string $mtime = null): array
    {
        return $this->requestJson(
            $runnerHandle->getAddress(),
            'PUT',
            $this->buildSessionPath($runnerHandle, 'files/' . static::encodePath($relativePath)),
            static::buildFileWriteOptions($bytes, $mode, $mtime),
            static::DEFAULT_CALL_TIMEOUT_SECONDS
        );
    }

    public function readManifest(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->requestJson($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'manifest'), [], static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    public function releaseSession(SandboxRunnerHandle $runnerHandle): array
    {
        return $this->requestJson($runnerHandle->getAddress(), 'DELETE', '/v1/sessions/' . rawurlencode($runnerHandle->sandboxId), [], static::DEFAULT_CALL_TIMEOUT_SECONDS);
    }

    /**
     * GET /v1/sessions of one pod: its session (none or one) with memory, disk and mount mode.
     *
     * @param string $runnerAddress
     * @return SandboxRunnerSessionList
     * @throws SandboxRunnerException
     */
    public function listRunnerSessions(string $runnerAddress): SandboxRunnerSessionList
    {
        return SandboxRunnerSessionList::fromArray(
            $this->requestJson($runnerAddress, 'GET', '/v1/sessions', [], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS),
            $runnerAddress
        );
    }

    public function findProcesses(SandboxRunnerHandle $runnerHandle): array
    {
        return static::buildProcesses($this->requestJson($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'processes'), [], static::ADMINISTRATION_CALL_TIMEOUT_SECONDS));
    }

    public function findRecentExecs(SandboxRunnerHandle $runnerHandle, int $limit): array
    {
        return static::buildExecRecords($this->requestJson(
            $runnerHandle->getAddress(),
            'GET',
            $this->buildSessionPath($runnerHandle, 'execs'),
            [RequestOptions::QUERY => ['limit' => max(1, min($limit, static::MAX_RECENT_EXECS))]],
            static::ADMINISTRATION_CALL_TIMEOUT_SECONDS
        ));
    }

    public function findSessionEvents(SandboxRunnerHandle $runnerHandle, int $limit): array
    {
        return static::buildSessionEvents($this->requestJson(
            $runnerHandle->getAddress(),
            'GET',
            $this->buildSessionPath($runnerHandle, 'events'),
            [RequestOptions::QUERY => ['limit' => max(1, min($limit, static::MAX_SESSION_EVENTS))]],
            static::ADMINISTRATION_CALL_TIMEOUT_SECONDS
        ));
    }

    public function readDiskUsage(SandboxRunnerHandle $runnerHandle): SandboxRunnerDiskUsage
    {
        return SandboxRunnerDiskUsage::fromArray($this->requestJson($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'disk'), [], static::DEFAULT_CALL_TIMEOUT_SECONDS));
    }

    public function listDirectory(SandboxRunnerHandle $runnerHandle, string $relativePath): SandboxRunnerDirectoryListing
    {
        $options = $relativePath !== '' ? [RequestOptions::QUERY => ['path' => $relativePath]] : [];
        return SandboxRunnerDirectoryListing::fromArray($this->requestJson($runnerHandle->getAddress(), 'GET', $this->buildSessionPath($runnerHandle, 'files'), $options, static::DEFAULT_CALL_TIMEOUT_SECONDS));
    }

    /**
     * GET /healthz of one runner pod.
     *
     * @param string $runnerAddress
     * @return SandboxRunnerHealth
     * @throws SandboxRunnerException when the pod does not answer (a broken pod answers 503 with its health)
     */
    public function readHealth(string $runnerAddress): SandboxRunnerHealth
    {
        $response = $this->getClient($runnerAddress)->request('GET', SandboxRunnerContract::ROUTE_HEALTH, [
            RequestOptions::TIMEOUT => static::ADMINISTRATION_CALL_TIMEOUT_SECONDS,
            RequestOptions::CONNECT_TIMEOUT => static::CONNECT_TIMEOUT_SECONDS * 3,
            RequestOptions::HTTP_ERRORS => false,
        ]);
        $decoded = json_decode((string)$response->getBody(), true);
        if (!is_array($decoded)) {
            throw SandboxRunnerException::fromRunner($response->getStatusCode(), 'INVALID_ANSWER', 'the runner answered no JSON object on /healthz');
        }
        return SandboxRunnerHealth::fromArray($decoded, $runnerAddress, $response->getStatusCode());
    }

    /**
     * Uses the given HTTP client for one address (tests); null goes back to the default client.
     *
     * @param string $runnerAddress
     * @param Client|null $client
     * @return void
     */
    public function setClientForAddress(string $runnerAddress, ?Client $client): void
    {
        if ($client === null) {
            unset($this->clientsByAddress[$runnerAddress]);
            return;
        }
        $this->clientsByAddress[$runnerAddress] = $client;
    }

    /**
     * @param array<string, mixed> $answer
     * @return SandboxRunnerProcess[]
     * @throws SandboxRunnerException
     */
    public static function buildProcesses(array $answer): array
    {
        $processes = [];
        foreach (SandboxRunnerAnswerReader::of($answer, 'processes answer')->requireObjectList('processes') as $processReader) {
            $processes[] = SandboxRunnerProcess::fromReader($processReader);
        }
        return $processes;
    }

    /**
     * @param array<string, mixed> $answer
     * @return SandboxRunnerExecRecord[]
     * @throws SandboxRunnerException
     */
    public static function buildExecRecords(array $answer): array
    {
        $execRecords = [];
        foreach (SandboxRunnerAnswerReader::of($answer, 'execs answer')->requireObjectList('execs') as $execReader) {
            $execRecords[] = SandboxRunnerExecRecord::fromReader($execReader);
        }
        return $execRecords;
    }

    /**
     * @param array<string, mixed> $answer
     * @return SandboxRunnerSessionEvent[]
     * @throws SandboxRunnerException
     */
    public static function buildSessionEvents(array $answer): array
    {
        $sessionEvents = [];
        foreach (SandboxRunnerAnswerReader::of($answer, 'events answer')->requireObjectList('events') as $eventReader) {
            $sessionEvents[] = SandboxRunnerSessionEvent::fromReader($eventReader);
        }
        return $sessionEvents;
    }

    /**
     * @param string $bytes
     * @param string|null $mode
     * @param string|null $mtime
     * @return array<string, mixed> the Guzzle options of a file PUT (raw body, Content-Length, mode and mtime)
     */
    public static function buildFileWriteOptions(string $bytes, ?string $mode, ?string $mtime): array
    {
        $query = [];
        if ($mode !== null && $mode !== '') {
            $query['mode'] = $mode;
        }
        if ($mtime !== null && $mtime !== '') {
            $query['mtime'] = $mtime;
        }
        return [
            RequestOptions::BODY => $bytes,
            RequestOptions::QUERY => $query,
            RequestOptions::HEADERS => ['Content-Length' => (string)strlen($bytes), 'Content-Type' => 'application/octet-stream'],
        ];
    }

    /**
     * @param SandboxRunnerHandle $runnerHandle
     * @param string $call
     * @return string
     */
    protected function buildSessionPath(SandboxRunnerHandle $runnerHandle, string $call): string
    {
        return '/v1/sessions/' . rawurlencode($runnerHandle->sandboxId) . '/' . $call;
    }

    /**
     * @param string $runnerAddress
     * @param string $method
     * @param string $path
     * @param array<string, mixed> $options
     * @param int $timeoutSeconds
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function requestJson(string $runnerAddress, string $method, string $path, array $options, int $timeoutSeconds): array
    {
        return $this->decodeJsonObject($this->request($runnerAddress, $method, $path, $options, $timeoutSeconds));
    }

    /**
     * @param string $runnerAddress
     * @param string $method
     * @param string $path
     * @param array<string, mixed> $options
     * @param int $timeoutSeconds
     * @return ResponseInterface a 2xx answer
     * @throws SandboxRunnerException
     */
    protected function request(string $runnerAddress, string $method, string $path, array $options, int $timeoutSeconds): ResponseInterface
    {
        return $this->sendRequest($this->getClient($runnerAddress), $method, $path, $options, $timeoutSeconds, $runnerAddress);
    }

    /**
     * @param string $runnerAddress
     * @return Client
     */
    protected function getClient(string $runnerAddress): Client
    {
        return $this->clientsByAddress[$runnerAddress] ??= new Client(['base_uri' => 'http://' . $runnerAddress]);
    }
}
