<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * The contract of the sandbox service (transport `service`): the public HTTP API `v1` (control plane with an API key,
 * data plane with a sandbox token). It is versioned on its own, independent of this package and of the runner's
 * contract ({@see SandboxRunnerContract}): applications on one service fleet no longer upgrade together. A service
 * reports its API version in `GET /healthz` (`apiVersion`) and per pool in `GET /v1/pools` (`runner.apiVersion`).
 *
 * Compatibility: the same major (`v1`, `v1.3`, `1.3.0` all serve `v1`).
 */
class SandboxServiceContract
{
    /** @var string The service API this package speaks */
    public const string API_VERSION = 'v1';

    /** @var string The control-plane header of the API key */
    public const string API_KEY_HEADER = 'X-API-Key';

    public const string ROUTE_HEALTH = '/healthz';

    public const string ROUTE_ME = '/v1/me';

    public const string ROUTE_POOLS = '/v1/pools';

    public const string ROUTE_SANDBOXES = '/v1/sandboxes';

    /** @var string Capability of a service runner: transfers run through the service's transfer role */
    public const string CAPABILITY_TRANSFER = 'transfer';

    /** @var string The event types of `GET {url}/execs/{id}/events` */
    public const string EVENT_STDOUT = 'stdout';
    public const string EVENT_STDERR = 'stderr';
    public const string EVENT_REQUEST = 'request';
    public const string EVENT_RESUMED = 'resumed';
    public const string EVENT_EXIT = 'exit';
    public const string EVENT_GAP = 'gap';
    public const string EVENT_HEARTBEAT = 'heartbeat';
    public const string EVENT_END = 'end';

    /** @var string `end.reason` when the command finished */
    public const string END_REASON_EXIT = 'exit';

    /**
     * Whether a service that reports `$apiVersion` serves this package: the same major as {@see API_VERSION}.
     *
     * @param string|null $apiVersion
     * @return bool
     */
    public static function isCompatibleApiVersion(?string $apiVersion): bool
    {
        $reportedMajor = static::extractMajor($apiVersion);
        return $reportedMajor !== null && $reportedMajor === static::extractMajor(static::API_VERSION);
    }

    /**
     * `1` of `v1`, `v1.2`, `1.2.0`; null when the text is no version.
     *
     * @param string|null $apiVersion
     * @return int|null
     */
    public static function extractMajor(?string $apiVersion): ?int
    {
        if ($apiVersion === null || preg_match('/^v?(\d+)(\.\d+){0,2}$/i', trim($apiVersion), $matches) !== 1) {
            return null;
        }
        return (int)$matches[1];
    }
}
