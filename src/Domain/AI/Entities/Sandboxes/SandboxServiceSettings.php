<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * The settings of the `service` transport (`AI.Sandbox.runner.service`, each replaced by its env variable when that is
 * set): where the sandbox service is, the application's API key, the pool to create in, headers of a gateway in front,
 * and how long one call may wait on the service side.
 *
 * `waitSeconds` bounds every call that waits on the service (create waiting for a free pod, the start of a command,
 * one long poll of a command's events): behind a gateway that cuts a connection after 10 s, 8 keeps every call below
 * the cut (the event cursor recovers a cut anyway). The service caps it at 60.
 */
class SandboxServiceSettings
{
    /** @var int The default wait of one call (seconds) */
    public const int DEFAULT_WAIT_SECONDS = 25;

    /** @var int The service's ceiling of one call's wait */
    public const int MAX_WAIT_SECONDS = 60;

    /** @var string The control-plane base URL, e.g. `https://sandbox.example.com` (no path) */
    public string $url = '';

    /** @var string The application's API key (`sbk_<keyId>_<secret>`); never logged */
    public string $apiKey = '';

    /** @var string|null The pool sandboxes are created in; null = the tenant's default pool */
    public ?string $pool = null;

    /** @var array<string, string> Headers every call carries (a gateway in front, e.g. X-Gateway-Token); never logged */
    public array $extraHeaders = [];

    public int $waitSeconds = self::DEFAULT_WAIT_SECONDS;

    /** @var int|null The lifetime asked for a sandbox token; null = the service's default (1 h) */
    public ?int $tokenTtlSeconds = null;

    /**
     * @return string[] what is missing for the transport to work; empty when configured
     */
    public function findMissingSettings(): array
    {
        $missingSettings = [];
        if (trim($this->url) === '') {
            $missingSettings[] = 'AI.Sandbox.runner.service.url (AGENT_SANDBOX_SERVICE_URL)';
        }
        if (trim($this->apiKey) === '') {
            $missingSettings[] = 'AI.Sandbox.runner.service.apiKey (AGENT_SANDBOX_SERVICE_API_KEY)';
        }
        return $missingSettings;
    }

    /**
     * The wait of one call, between 0 and {@see MAX_WAIT_SECONDS}.
     *
     * @return int
     */
    public function getEffectiveWaitSeconds(): int
    {
        return max(0, min($this->waitSeconds, static::MAX_WAIT_SECONDS));
    }

    /**
     * The `extraHeaders` setting: an array of name => value, or (from the env variable) a JSON object.
     *
     * @param mixed $extraHeadersSetting
     * @return array<string, string>
     */
    public static function parseExtraHeaders(mixed $extraHeadersSetting): array
    {
        if (is_string($extraHeadersSetting)) {
            $extraHeadersSetting = trim($extraHeadersSetting) === '' ? [] : json_decode($extraHeadersSetting, true);
        }
        if (!is_array($extraHeadersSetting)) {
            return [];
        }
        $extraHeaders = [];
        foreach ($extraHeadersSetting as $headerName => $headerValue) {
            if (!is_string($headerName) || preg_match('/^[A-Za-z0-9-]+$/', $headerName) !== 1 || !is_scalar($headerValue)) {
                continue;
            }
            $extraHeaders[$headerName] = (string)$headerValue;
        }
        return $extraHeaders;
    }
}
