<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * The handle of one sandbox session: everything a call of the session needs, kept in the shared cache with the
 * {@see SandboxSession} (one handle per workspace), so every worker and process reaches the same sandbox.
 *
 * - `direct` (the runner pods without a service in between, transport of 0.6): `url` is `http://<pod ip>:<port>`,
 *   `sandboxId` the runner's session id; no token.
 * - `service` (the sandbox service, API v1): `url` is the data-plane URL the create answer returned
 *   (`…/v1/sandboxes/<id>`), `sandboxId` the sandbox id, `token` the short-lived sandbox token with its expiry. A token
 *   refresh replaces `token` and `tokenExpiresAt` in place; the next store of the session keeps the new token.
 *
 * The transport stays with the handle: a session claimed over `direct` is served over `direct` until it ends, also
 * when the setting moved to `service` meanwhile (and back), so a switch of `AI.Sandbox.runner.transport` never breaks a
 * live session.
 */
class SandboxRunnerHandle
{
    /** @var string The runner pods directly (pod address pinned per session) */
    public const string TRANSPORT_DIRECT = 'direct';

    /** @var string The sandbox service (control plane with an API key, data plane with a sandbox token) */
    public const string TRANSPORT_SERVICE = 'service';

    /** @var string[] */
    public const array TRANSPORTS = [self::TRANSPORT_DIRECT, self::TRANSPORT_SERVICE];

    public string $transport = self::TRANSPORT_DIRECT;

    /** @var string direct: `http://ip:port` of the pod; service: the sandbox's data-plane URL */
    public string $url = '';

    /** @var string direct: the runner's session id; service: the sandbox id */
    public string $sandboxId = '';

    /** @var string|null The sandbox token (service only) */
    public ?string $token = null;

    /** @var int|null Unix time the token expires (service only) */
    public ?int $tokenExpiresAt = null;

    /** @var string The pool the sandbox runs in */
    public string $pool = SandboxRunnerPool::DEFAULT_POOL_NAME;

    /**
     * The handle of a session claimed on one runner pod.
     *
     * @param string $runnerAddress `ip:port`
     * @param string $sessionId
     * @param string $poolName
     * @return static
     */
    public static function forDirectSession(string $runnerAddress, string $sessionId, string $poolName = SandboxRunnerPool::DEFAULT_POOL_NAME): static
    {
        $sandboxRunnerHandle = new static();
        $sandboxRunnerHandle->transport = static::TRANSPORT_DIRECT;
        $sandboxRunnerHandle->url = static::buildDirectUrl($runnerAddress);
        $sandboxRunnerHandle->sandboxId = $sessionId;
        $sandboxRunnerHandle->pool = $poolName;
        return $sandboxRunnerHandle;
    }

    /**
     * The handle of a sandbox of the service.
     *
     * @param string $url the data-plane URL of the sandbox
     * @param string $sandboxId
     * @param string|null $token
     * @param int|null $tokenExpiresAt unix time
     * @param string $poolName
     * @return static
     */
    public static function forServiceSandbox(string $url, string $sandboxId, ?string $token, ?int $tokenExpiresAt, string $poolName = SandboxRunnerPool::DEFAULT_POOL_NAME): static
    {
        $sandboxRunnerHandle = new static();
        $sandboxRunnerHandle->transport = static::TRANSPORT_SERVICE;
        $sandboxRunnerHandle->url = rtrim($url, '/');
        $sandboxRunnerHandle->sandboxId = $sandboxId;
        $sandboxRunnerHandle->token = $token;
        $sandboxRunnerHandle->tokenExpiresAt = $tokenExpiresAt;
        $sandboxRunnerHandle->pool = $poolName;
        return $sandboxRunnerHandle;
    }

    /**
     * @param array<string, mixed> $cachedValue
     * @return static
     */
    public static function fromArray(array $cachedValue): static
    {
        $sandboxRunnerHandle = new static();
        $transport = (string)($cachedValue['transport'] ?? static::TRANSPORT_DIRECT);
        $sandboxRunnerHandle->transport = in_array($transport, static::TRANSPORTS, true) ? $transport : static::TRANSPORT_DIRECT;
        $sandboxRunnerHandle->url = (string)($cachedValue['url'] ?? '');
        $sandboxRunnerHandle->sandboxId = (string)($cachedValue['sandboxId'] ?? '');
        $sandboxRunnerHandle->token = is_string($cachedValue['token'] ?? null) && $cachedValue['token'] !== '' ? $cachedValue['token'] : null;
        $sandboxRunnerHandle->tokenExpiresAt = is_numeric($cachedValue['tokenExpiresAt'] ?? null) ? (int)$cachedValue['tokenExpiresAt'] : null;
        $sandboxRunnerHandle->pool = (string)($cachedValue['pool'] ?? SandboxRunnerPool::DEFAULT_POOL_NAME);
        return $sandboxRunnerHandle;
    }

    /**
     * @return array<string, mixed> the value kept in the cache
     */
    public function toArray(): array
    {
        return [
            'transport' => $this->transport,
            'url' => $this->url,
            'sandboxId' => $this->sandboxId,
            'token' => $this->token,
            'tokenExpiresAt' => $this->tokenExpiresAt,
            'pool' => $this->pool,
        ];
    }

    public function isService(): bool
    {
        return $this->transport === static::TRANSPORT_SERVICE;
    }

    /**
     * The address a log line or the admin screen shows: `ip:port` of the pod (direct), the sandbox URL (service).
     *
     * @return string
     */
    public function getAddress(): string
    {
        if ($this->transport === static::TRANSPORT_DIRECT) {
            return (string)preg_replace('#^https?://#', '', $this->url);
        }
        return $this->url;
    }

    /**
     * Whether the token is missing or expires within `$marginSeconds`.
     *
     * @param int $marginSeconds
     * @param int|null $now unix time; null = now
     * @return bool
     */
    public function isTokenExpiring(int $marginSeconds, ?int $now = null): bool
    {
        if ($this->token === null || $this->token === '') {
            return true;
        }
        if ($this->tokenExpiresAt === null) {
            return false;
        }
        return $this->tokenExpiresAt - $marginSeconds <= ($now ?? time());
    }

    /**
     * @param string $runnerAddress `ip:port` or already a URL
     * @return string
     */
    public static function buildDirectUrl(string $runnerAddress): string
    {
        if ($runnerAddress === '' || preg_match('#^https?://#', $runnerAddress) === 1) {
            return $runnerAddress;
        }
        return 'http://' . $runnerAddress;
    }
}
