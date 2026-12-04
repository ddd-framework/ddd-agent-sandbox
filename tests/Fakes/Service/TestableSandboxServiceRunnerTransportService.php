<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Service;

use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceSettings;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxServiceRunnerTransportService;
use GuzzleHttp\Client;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use Psr\Http\Message\ResponseInterface;

/** The service transport on a given Guzzle handler (a mock queue or the fake service), with recorded instead of slept pauses */
class TestableSandboxServiceRunnerTransportService extends SandboxServiceRunnerTransportService
{
    /** @var int[] the pauses asked for, in milliseconds */
    public array $pausesMilliseconds = [];

    /** @var array<int, array{request: \Psr\Http\Message\RequestInterface, options: array<string, mixed>}> Guzzle's history */
    public array $history = [];

    /**
     * @param callable $handler a MockHandler or {@see FakeSandboxServiceHandler}
     * @param SandboxServiceSettings|null $sandboxServiceSettings null = url and key of the fake service, wait 8 s
     */
    public function __construct(callable $handler, ?SandboxServiceSettings $sandboxServiceSettings = null)
    {
        $handlerStack = HandlerStack::create($handler);
        $handlerStack->push(Middleware::history($this->history));
        $this->useHttpClient(new Client(['handler' => $handlerStack]));
        $this->useSettings($sandboxServiceSettings ?? static::buildSettings());
    }

    public static function buildSettings(int $waitSeconds = 8): SandboxServiceSettings
    {
        $sandboxServiceSettings = new SandboxServiceSettings();
        $sandboxServiceSettings->url = FakeSandboxServiceHandler::BASE_URL;
        $sandboxServiceSettings->apiKey = FakeSandboxServiceHandler::API_KEY;
        $sandboxServiceSettings->waitSeconds = $waitSeconds;
        $sandboxServiceSettings->extraHeaders = ['X-Gateway-Token' => 'gw-test'];
        return $sandboxServiceSettings;
    }

    /** @var float the fake clock (unix seconds): moves only by the pauses and by {@see advanceClock()} */
    public float $clockSeconds = 1800000000.0;

    /** @var float seconds every HTTP call moves the clock (a call that waits for a connect timeout takes time) */
    public float $secondsPerCall = 0.0;

    /**
     * @return int the execs this process keeps a cursor or answered requests of
     */
    public function countKeptExecStates(): int
    {
        return count(array_unique(array_merge(array_keys($this->eventCursorsByExecId), array_keys($this->answeredRequestIdsByExecId))));
    }

    public function advanceClock(float $seconds): void
    {
        $this->clockSeconds += $seconds;
    }

    protected function readClockSeconds(): float
    {
        return $this->clockSeconds;
    }

    protected function pauseMilliseconds(int $milliseconds): void
    {
        $this->pausesMilliseconds[] = $milliseconds;
        $this->clockSeconds += $milliseconds / 1000;
    }

    protected function sendRequest(Client $client, string $method, string $uri, array $options, int|float $timeoutSeconds, string $peerLabel, ?float $connectTimeoutSeconds = null): ResponseInterface
    {
        $this->clockSeconds += $this->secondsPerCall;
        return parent::sendRequest($client, $method, $uri, $options, $timeoutSeconds, $peerLabel, $connectTimeoutSeconds);
    }
}
