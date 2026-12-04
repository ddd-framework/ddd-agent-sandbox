<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * One request of the in-session `drive` CLI a paused command waits on ({@see SandboxExecView::$driveRequests}): the
 * host answers it by its request id (`{requestId, ok, message}`).
 *
 * @phpstan-consistent-constructor
 */
class SandboxExecDriveRequest extends ValueObject
{
    /** @var string The id the answer names */
    public string $requestId = '';

    /** @var string The drive verb (commit, pull, get, pin, …) */
    public string $verb = '';

    /** @var array<string, mixed> The verb's arguments as the runner sent them (its wire payload, passed on unchanged) */
    public array $payload = [];

    /**
     * @param array<string, mixed> $wireRequest one entry of the runner's `requests` (`{requestId, verb, payload}`)
     * @return static
     */
    public static function fromWireRequest(array $wireRequest): static
    {
        $sandboxExecDriveRequest = new static();
        $sandboxExecDriveRequest->requestId = (string)($wireRequest['requestId'] ?? '');
        $sandboxExecDriveRequest->verb = (string)($wireRequest['verb'] ?? '');
        $sandboxExecDriveRequest->payload = is_array($wireRequest['payload'] ?? null) ? $wireRequest['payload'] : [];
        return $sandboxExecDriveRequest;
    }

    /**
     * Keyed by the object: two requests with the same (or no) id both stay and keep their order, every one is answered.
     */
    public function uniqueKey(): string
    {
        return self::uniqueKeyStatic((string)spl_object_id($this));
    }
}
