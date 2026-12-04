<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Service;

use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Promise\Create;
use GuzzleHttp\Promise\PromiseInterface;
use GuzzleHttp\Psr7\Response;
use Psr\Http\Message\RequestInterface;
use Throwable;

/**
 * The sandbox service API v1 in memory, as a Guzzle handler: control plane (create, list, release, token) with an API
 * key, data plane (restore, execs and their events, files, manifest) with the sandbox token. Commands behave like the
 * fake runner's (`rm -f --`, `echo x > y`, anything else exits 0) and finish at once in the start answer.
 *
 * Failures are injected per route: {@see failNext()} answers the next call of a route with a given status and code
 * (or a connection that never opens), {@see dropSandbox()} lets a sandbox vanish (pod lost), {@see expireTokens()}
 * makes every current token expire.
 *
 * As the real service: every sandbox has a `restoreState` (none, running, done; in the create
 * answer and in `GET /v1/sandboxes/{id}`), execs answer `409 NOT_RESTORED` before `done` (files stay open), a start
 * with a `clientExecId` it saw already answers 200 with the first start's view and runs nothing, a token refresh keeps
 * the older tokens valid (only `revokeOlder` drops them).
 */
class FakeSandboxServiceHandler
{
    public const string BASE_URL = 'https://sandbox.test';

    public const string API_KEY = 'sbk_testkey00001_secret';

    /** @var int How many sandboxes may live at once (the pool) */
    public int $capacity = 1;

    /** @var array<string, array{workspaceKey: string, files: array<string, string>, env: array<string, string>, tokens: string[], restoreState: string, startsByClientExecId: array<string, array<string, mixed>>}> by sandbox id */
    public array $sandboxesById = [];

    /** @var array<int, array{method: string, path: string, headers: array<string, string>, body: mixed}> every request */
    public array $requests = [];

    /** @var string[] every command run, in order */
    public array $executedCommands = [];

    /** @var int */
    public int $createCount = 0;

    /** @var int */
    public int $tokenCount = 0;

    /** @var array<string, array<int, array{status: int, code: string}|null>> injected failures by route key; null = no connection */
    protected array $failuresByRoute = [];

    /** @var string[] tokens that answer TOKEN_EXPIRED */
    protected array $expiredTokens = [];

    /** @var array<string, string[]> restore states `GET /v1/sandboxes/{id}` reports before the real one, by sandbox id */
    public array $restoreStatesToReport = [];

    /**
     * A sandbox of the key whose creator ended before its restore (bound, never restored).
     *
     * @return string the sandbox id
     */
    public function addUnrestoredSandbox(string $workspaceKey): string
    {
        $this->createCount++;
        $sandboxId = 'sbx_' . str_pad((string)$this->createCount, 26, 'a', STR_PAD_LEFT);
        $this->sandboxesById[$sandboxId] = $this->buildSandbox($workspaceKey, []);
        return $sandboxId;
    }

    /**
     * The next call of `$routeKey` fails: with `$status` and `$code`, or (status 0) without a connection.
     *
     * @param string $routeKey create, release, token, restore, exec, files.put, files.get, manifest, events
     * @param int $status
     * @param string $code
     * @return void
     */
    public function failNext(string $routeKey, int $status, string $code): void
    {
        $this->failuresByRoute[$routeKey][] = $status === 0 ? null : ['status' => $status, 'code' => $code];
    }

    /** The sandbox is gone (its pod was lost): every later call of it answers 410 SANDBOX_GONE */
    public function dropSandbox(string $sandboxId): void
    {
        unset($this->sandboxesById[$sandboxId]);
    }

    /** Every token issued so far answers TOKEN_EXPIRED from now on */
    public function expireTokens(): void
    {
        foreach ($this->sandboxesById as $sandbox) {
            array_push($this->expiredTokens, ...$sandbox['tokens']);
        }
    }

    /**
     * @return string|null the id of the one live sandbox of the key
     */
    public function findSandboxIdOfKey(string $workspaceKey): ?string
    {
        foreach ($this->sandboxesById as $sandboxId => $sandbox) {
            if ($sandbox['workspaceKey'] === $workspaceKey) {
                return (string)$sandboxId;
            }
        }
        return null;
    }

    /**
     * @return string[] `METHOD path` of every request, in order
     */
    public function findRequestLines(): array
    {
        return array_map(static fn(array $request): string => $request['method'] . ' ' . $request['path'], $this->requests);
    }

    public function __invoke(RequestInterface $request, array $options): PromiseInterface
    {
        try {
            return Create::promiseFor($this->handle($request));
        } catch (Throwable $throwable) {
            return Create::rejectionFor($throwable);
        }
    }

    protected function handle(RequestInterface $request): Response
    {
        $method = $request->getMethod();
        $path = $request->getUri()->getPath();
        parse_str($request->getUri()->getQuery(), $query);
        $rawBody = (string)$request->getBody();
        $body = json_decode($rawBody, true);
        $headers = [];
        foreach ($request->getHeaders() as $headerName => $headerValues) {
            $headers[strtolower($headerName)] = implode(',', $headerValues);
        }
        $this->requests[] = ['method' => $method, 'path' => $path, 'headers' => $headers, 'body' => is_array($body) ? $body : $rawBody];
        if (preg_match('#^/v1/sandboxes(?:/([^/]+))?(?:/(.*))?$#', $path, $matches) !== 1) {
            return $this->error(404, 'ROUTE_NOT_FOUND');
        }
        $sandboxId = isset($matches[1]) ? rawurldecode($matches[1]) : null;
        $rest = $matches[2] ?? '';
        $isControl = $sandboxId === null || $rest === '' || $rest === 'token';
        $routeKey = $this->buildRouteKey($method, $sandboxId, $rest);
        if (($this->failuresByRoute[$routeKey] ?? []) !== []) {
            $failure = array_shift($this->failuresByRoute[$routeKey]);
            if ($failure === null) {
                throw new ConnectException('connection refused', $request);
            }
            if ($routeKey === 'restore' && $failure['code'] === 'ALREADY_RESTORED' && isset($this->sandboxesById[$sandboxId])) {
                // another process restored the sandbox first (with the same files)
                $this->handleData($method, $sandboxId, $rest, is_array($body) ? $body : [], $rawBody, $query);
            }
            if ($failure['code'] === 'UPSTREAM_UNCLEAR' && isset($this->sandboxesById[$sandboxId]) && !$isControl) {
                // the edge's call reached the runner, its answer was lost: the call took effect
                $this->handleData($method, $sandboxId, $rest, is_array($body) ? $body : [], $rawBody, $query);
            }
            return $this->error($failure['status'], $failure['code']);
        }
        if ($isControl) {
            if (($headers['x-api-key'] ?? '') !== static::API_KEY) {
                return $this->error(401, 'UNAUTHENTICATED');
            }
            return $this->handleControl($method, $sandboxId, $rest, is_array($body) ? $body : []);
        }
        if (!isset($this->sandboxesById[$sandboxId])) {
            return $this->error(410, 'SANDBOX_GONE');
        }
        $token = substr($headers['authorization'] ?? '', strlen('Bearer '));
        if (in_array($token, $this->expiredTokens, true)) {
            return $this->error(401, 'TOKEN_EXPIRED');
        }
        if (!in_array($token, $this->sandboxesById[$sandboxId]['tokens'], true)) {
            return $this->error(401, 'TOKEN_INVALID');
        }
        return $this->handleData($method, $sandboxId, $rest, is_array($body) ? $body : [], $rawBody, $query);
    }

    protected function buildRouteKey(string $method, ?string $sandboxId, string $rest): string
    {
        if ($sandboxId === null) {
            return $method === 'POST' ? 'create' : 'list';
        }
        if ($rest === '') {
            return $method === 'DELETE' ? 'release' : 'get';
        }
        if ($rest === 'token' || $rest === 'restore' || $rest === 'manifest') {
            return $rest;
        }
        if ($rest === 'execs') {
            return 'exec';
        }
        if (str_starts_with($rest, 'execs/') && str_ends_with($rest, '/continue')) {
            return 'continue';
        }
        if (str_starts_with($rest, 'execs/') && str_ends_with($rest, '/events')) {
            return 'events';
        }
        if (str_starts_with($rest, 'files/')) {
            return $method === 'PUT' ? 'files.put' : 'files.get';
        }
        return $rest;
    }

    /**
     * @param array<string, mixed> $body
     */
    protected function handleControl(string $method, ?string $sandboxId, string $rest, array $body): Response
    {
        if ($sandboxId === null && $method === 'POST') {
            $workspaceKey = (string)($body['workspaceKey'] ?? '');
            $existingId = $this->findSandboxIdOfKey($workspaceKey);
            if ($existingId !== null) {
                // created: false carries a fresh token of the same generation (the older ones stay valid)
                $this->sandboxesById[$existingId]['tokens'][] = $this->issueToken();
                return $this->json(200, $this->buildCreateAnswer($existingId, false));
            }
            if (count($this->sandboxesById) >= $this->capacity) {
                return $this->error(503, 'CAPACITY_EXHAUSTED', ['Retry-After' => '2']);
            }
            $this->createCount++;
            $newId = 'sbx_' . str_pad((string)$this->createCount, 26, 'a', STR_PAD_LEFT);
            $this->sandboxesById[$newId] = $this->buildSandbox($workspaceKey, (array)($body['env'] ?? []));
            return $this->json(201, $this->buildCreateAnswer($newId, true));
        }
        if ($sandboxId === null) {
            $entries = [];
            foreach ($this->sandboxesById as $listedId => $sandbox) {
                $entries[] = ['sandboxId' => $listedId, 'workspaceKey' => $sandbox['workspaceKey'], 'state' => 'ready', 'pool' => 'default', 'createdAt' => '2026-12-03T18:00:00Z', 'lastActivityAt' => '2026-12-03T18:00:00Z', 'runningExecs' => 0];
            }
            return $this->json(200, ['sandboxes' => $entries]);
        }
        if (!isset($this->sandboxesById[$sandboxId])) {
            return $this->error(410, 'SANDBOX_GONE');
        }
        if ($rest === 'token') {
            $token = $this->issueToken();
            // a refresh keeps the older tokens valid until they expire; only revokeOlder drops them
            $this->sandboxesById[$sandboxId]['tokens'] = ($body['revokeOlder'] ?? false) === true ? [$token] : [...$this->sandboxesById[$sandboxId]['tokens'], $token];
            return $this->json(200, ['token' => $token, 'tokenExpiresAt' => gmdate('Y-m-d\TH:i:s\Z', time() + 3600)]);
        }
        if ($method === 'GET' && $rest === '') {
            $restoreState = ($this->restoreStatesToReport[$sandboxId] ?? []) !== []
                ? array_shift($this->restoreStatesToReport[$sandboxId])
                : $this->sandboxesById[$sandboxId]['restoreState'];
            return $this->json(200, ['sandboxId' => $sandboxId, 'workspaceKey' => $this->sandboxesById[$sandboxId]['workspaceKey'], 'state' => 'ready', 'restoreState' => $restoreState, 'pool' => 'default']);
        }
        if ($method === 'DELETE') {
            unset($this->sandboxesById[$sandboxId]);
            return $this->json(200, ['released' => true, 'durationMs' => 3]);
        }
        return $this->error(404, 'ROUTE_NOT_FOUND');
    }

    /**
     * @param array<string, mixed> $body
     * @param array<string, mixed> $query
     */
    protected function handleData(string $method, string $sandboxId, string $rest, array $body, string $rawBody, array $query): Response
    {
        $sandbox = &$this->sandboxesById[$sandboxId];
        if ($rest === 'restore') {
            if ($sandbox['restoreState'] !== 'none') {
                return $this->error(409, 'ALREADY_RESTORED');
            }
            $sandbox['restoreState'] = 'done';
            foreach ((array)($body['files'] ?? []) as $file) {
                $sandbox['files'][(string)$file['path']] = (string)base64_decode((string)$file['contentBase64']);
            }
            return $this->json(200, ['restoredFiles' => count((array)($body['files'] ?? [])), 'mode' => (string)($body['mode'] ?? 'files')]);
        }
        if (($rest === 'execs' || str_starts_with($rest, 'execs/')) && $sandbox['restoreState'] !== 'done') {
            return $this->error(409, 'NOT_RESTORED');
        }
        if ($rest === 'execs' && $method === 'POST') {
            $clientExecId = (string)($body['clientExecId'] ?? '');
            if ($clientExecId !== '' && isset($sandbox['startsByClientExecId'][$clientExecId])) {
                // the same start again: nothing runs, the first start's view
                return $this->json(200, $sandbox['startsByClientExecId'][$clientExecId]);
            }
            $command = (string)($body['command'] ?? '');
            $this->executedCommands[] = $command;
            if (str_starts_with($command, 'rm -f -- ')) {
                foreach (str_getcsv(substr($command, strlen('rm -f -- ')), ' ', "'", '\\') as $removedPath) {
                    unset($sandbox['files'][$removedPath]);
                }
            }
            if (preg_match('/^echo (\S+) > (\S+)$/', $command, $matches) === 1) {
                $sandbox['files'][$matches[2]] = $matches[1] . "\n";
            }
            $execId = 'x_' . count($this->executedCommands);
            if (($body['background'] ?? false) === true) {
                $startView = ['execId' => $execId, 'state' => 'running'];
            } else {
                $result = ['status' => 'OK', 'exitCode' => 0, 'durationMs' => 4, 'cwd' => (string)($body['cwd'] ?? '/workspace'), 'stdout' => ['head' => '', 'tail' => ''], 'stderr' => ['head' => '', 'tail' => '']];
                $startView = ['execId' => $execId, 'state' => 'finished', 'result' => $result];
            }
            if ($clientExecId !== '') {
                $sandbox['startsByClientExecId'][$clientExecId] = $startView;
            }
            return $this->json(201, $startView);
        }
        if (str_starts_with($rest, 'execs/') && str_ends_with($rest, '/continue')) {
            return $this->json(202, ['state' => 'running']);
        }
        if (str_starts_with($rest, 'files/')) {
            $relativePath = implode('/', array_map('rawurldecode', explode('/', substr($rest, strlen('files/')))));
            if ($method === 'PUT') {
                $sandbox['files'][$relativePath] = $rawBody;
                return $this->json(200, ['path' => $relativePath, 'size' => strlen($rawBody), 'sha256' => hash('sha256', $rawBody)]);
            }
            if (!isset($sandbox['files'][$relativePath])) {
                return $this->error(404, 'FILE_NOT_FOUND');
            }
            return new Response(200, ['Content-Type' => 'application/octet-stream'], $sandbox['files'][$relativePath]);
        }
        if ($rest === 'manifest') {
            $manifestFiles = [];
            foreach ($sandbox['files'] as $path => $bytes) {
                $manifestFiles[] = ['path' => (string)$path, 'size' => strlen($bytes), 'sha256' => hash('sha256', $bytes), 'mtime' => '2026-12-03T18:00:00Z', 'mode' => '0644'];
            }
            return $this->json(200, ['files' => $manifestFiles, 'count' => count($manifestFiles), 'totalBytes' => 0]);
        }
        return $this->error(404, 'ROUTE_NOT_FOUND');
    }

    /**
     * @return array<string, mixed>
     */
    protected function buildCreateAnswer(string $sandboxId, bool $created): array
    {
        return [
            'sandboxId' => $sandboxId,
            'created' => $created,
            'state' => 'ready',
            'url' => static::BASE_URL . '/v1/sandboxes/' . $sandboxId,
            'restoreState' => $this->sandboxesById[$sandboxId]['restoreState'],
            'token' => $this->sandboxesById[$sandboxId]['tokens'][array_key_last($this->sandboxesById[$sandboxId]['tokens'])],
            'tokenExpiresAt' => gmdate('Y-m-d\TH:i:s\Z', time() + 3600),
            'pool' => 'default',
            'uid' => 20001,
            'workspace' => '/workspace',
        ];
    }

    /**
     * @param array<string, string> $environment
     * @return array<string, mixed> a bound sandbox, not restored yet
     */
    protected function buildSandbox(string $workspaceKey, array $environment): array
    {
        return ['workspaceKey' => $workspaceKey, 'files' => [], 'env' => $environment, 'tokens' => [$this->issueToken()], 'restoreState' => 'none', 'startsByClientExecId' => []];
    }

    protected function issueToken(): string
    {
        $this->tokenCount++;
        return 'tok_' . $this->tokenCount;
    }

    /**
     * @param array<string, mixed> $data
     */
    protected function json(int $status, array $data): Response
    {
        return new Response($status, ['Content-Type' => 'application/json'], (string)json_encode($data));
    }

    /**
     * @param array<string, string> $headers
     */
    protected function error(int $status, string $code, array $headers = []): Response
    {
        return new Response($status, ['Content-Type' => 'application/json'] + $headers, (string)json_encode(['error' => $code, 'message' => strtolower($code), 'requestId' => 'req-test']));
    }
}
