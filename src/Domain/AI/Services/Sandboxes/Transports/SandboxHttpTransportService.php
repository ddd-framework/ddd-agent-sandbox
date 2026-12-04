<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Transports;

use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Infrastructure\Services\Service;
use GuzzleHttp\Client;
use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Exception\GuzzleException;
use GuzzleHttp\RequestOptions;
use Psr\Http\Message\ResponseInterface;

/**
 * What both transports share: one HTTP call with its time limits, a non-2xx answer turned into
 * {@see SandboxRunnerException} (`{"error": CODE, "message": …}` of the runner and of the service alike), and the
 * difference between "never connected" (UNREACHABLE, safe to repeat) and "connected, then no answer" (NO_ANSWER, the
 * other side may have acted).
 */
abstract class SandboxHttpTransportService extends Service
{
    /** @var float Seconds to open a connection. In-cluster a live pod connects in milliseconds; right after a rollout a
     * new pod's SYNs can be dropped for a while, so the caller moves on (next pod) or retries instead of waiting */
    public const float CONNECT_TIMEOUT_SECONDS = 1.0;

    /** @var int Seconds a call may take beyond the command's own timeout (runner bookkeeping, the kill grace) */
    public const int CALL_TIMEOUT_MARGIN_SECONDS = 20;

    /** @var int Seconds for calls without a command (claim, files, manifest, release) */
    public const int DEFAULT_CALL_TIMEOUT_SECONDS = 60;

    /** @var int Seconds for an administration read (a busy runner must not hold a list) */
    public const int ADMINISTRATION_CALL_TIMEOUT_SECONDS = 10;

    /** @var int The commands a runner keeps per session (its ring buffer) */
    public const int MAX_RECENT_EXECS = 100;

    /** @var int The events a runner keeps per session (its ring buffer) */
    public const int MAX_SESSION_EVENTS = 200;

    /**
     * One call; answers a 2xx response.
     *
     * @param Client $client
     * @param string $method
     * @param string $uri a path (base URI of the client) or an absolute URL
     * @param array<string, mixed> $options Guzzle options
     * @param int|float $timeoutSeconds
     * @param string $peerLabel what the error message names (`ip:port`, `sandbox service`); never a secret
     * @param float|null $connectTimeoutSeconds null = {@see CONNECT_TIMEOUT_SECONDS}
     * @return ResponseInterface
     * @throws SandboxRunnerException
     */
    protected function sendRequest(Client $client, string $method, string $uri, array $options, int|float $timeoutSeconds, string $peerLabel, ?float $connectTimeoutSeconds = null): ResponseInterface
    {
        $options[RequestOptions::TIMEOUT] = $timeoutSeconds;
        $options[RequestOptions::CONNECT_TIMEOUT] = $connectTimeoutSeconds ?? static::CONNECT_TIMEOUT_SECONDS;
        $options[RequestOptions::HTTP_ERRORS] = false;
        // never follow a redirect: the API key, the token and the gateway headers stay with the configured origin
        // (Guzzle strips only Authorization and Cookie on a host change); a 3xx is an error answer like any other
        $options[RequestOptions::ALLOW_REDIRECTS] = false;
        try {
            $response = $client->request($method, $uri, $options);
        } catch (GuzzleException $guzzleException) {
            throw SandboxRunnerException::fromRunner(
                0,
                static::wasConnected($guzzleException) ? SandboxRunnerException::NO_ANSWER : SandboxRunnerException::UNREACHABLE,
                'no answer from ' . $peerLabel . ' (' . get_class($guzzleException) . ')'
            );
        }
        $statusCode = $response->getStatusCode();
        if ($statusCode >= 200 && $statusCode < 300) {
            return $response;
        }
        throw static::buildExceptionOfResponse($response);
    }

    /**
     * @param ResponseInterface $response a non-2xx answer
     * @return SandboxRunnerException
     */
    public static function buildExceptionOfResponse(ResponseInterface $response): SandboxRunnerException
    {
        $statusCode = $response->getStatusCode();
        $decoded = json_decode((string)$response->getBody(), true);
        $errorBody = is_array($decoded) ? $decoded : [];
        $retryAfter = $response->getHeaderLine('Retry-After');
        if ($retryAfter !== '' && !isset($errorBody['retryAfterSeconds']) && is_numeric($retryAfter)) {
            $errorBody['retryAfterSeconds'] = (int)$retryAfter;
        }
        return SandboxRunnerException::fromRunner(
            $statusCode,
            is_string($errorBody['error'] ?? null) ? $errorBody['error'] : 'HTTP_' . $statusCode,
            is_string($errorBody['message'] ?? null) ? $errorBody['message'] : 'no message',
            $errorBody
        );
    }

    /**
     * @param ResponseInterface $response
     * @param string $context
     * @return array<string, mixed>
     * @throws SandboxRunnerException
     */
    protected function decodeJsonObject(ResponseInterface $response, string $context = 'the runner'): array
    {
        $decoded = json_decode((string)$response->getBody(), true);
        if (!is_array($decoded)) {
            throw SandboxRunnerException::fromRunner($response->getStatusCode(), 'INVALID_ANSWER', $context . ' answered no JSON object');
        }
        return $decoded;
    }

    /**
     * Whether the request may have reached the other side before it failed. Then it may have acted on it (a command
     * ran), and the call is not repeated: NO_ANSWER instead of UNREACHABLE. Only a connection that never opened is "not
     * sent": a ConnectException whose handler reports no connect time (curl) or none at all (the stream handler throws
     * it only for a refused connection). Any other failure — also one without transfer facts — may have been sent.
     *
     * @param GuzzleException $guzzleException
     * @return bool
     */
    public static function wasConnected(GuzzleException $guzzleException): bool
    {
        if (!$guzzleException instanceof ConnectException) {
            return true;
        }
        return (float)($guzzleException->getHandlerContext()['connect_time'] ?? 0.0) > 0.0;
    }

    /**
     * @param string $relativePath
     * @return string the path with every segment URL-encoded
     */
    protected static function encodePath(string $relativePath): string
    {
        return implode('/', array_map('rawurlencode', explode('/', $relativePath)));
    }
}
