<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxDirectRunnerTransportService;
use GuzzleHttp\Client;
use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Exception\RequestException;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Psr7\Request;
use GuzzleHttp\Psr7\Response;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;

/**
 * The `direct` transport at the HTTP level (Guzzle mock handler) through the client: the routes and bodies of the
 * runner contract 0.6, time limits, error codes and the difference between UNREACHABLE and NO_ANSWER — unchanged from
 * 0.6.1, now reached through a session handle.
 */
class SandboxDirectRunnerTransportTest extends TestCase
{
    protected const string RUNNER_ADDRESS = '10.0.0.5:8080';

    protected MockHandler $mockHandler;

    /** @var array<int, array{request: RequestInterface, options: array<string, mixed>}> */
    protected array $history = [];

    protected SandboxRunnerClientService $sandboxRunnerClientService;

    protected function setUp(): void
    {
        $this->mockHandler = new MockHandler();
        $this->history = [];
        $handlerStack = HandlerStack::create($this->mockHandler);
        $handlerStack->push(Middleware::history($this->history));
        $sandboxDirectRunnerTransportService = new SandboxDirectRunnerTransportService();
        $sandboxDirectRunnerTransportService->setClientForAddress(self::RUNNER_ADDRESS, new Client(['handler' => $handlerStack, 'base_uri' => 'http://' . self::RUNNER_ADDRESS]));
        $this->sandboxRunnerClientService = new SandboxRunnerClientService();
        $this->sandboxRunnerClientService->useTransport($sandboxDirectRunnerTransportService);
    }

    public function testAClaimAndAForegroundCommandUseTheSessionRoutes(): void
    {
        $this->queueJson(201, ['sessionId' => 's_1', 'uid' => 20001, 'workspace' => '/workspace', 'restoredFiles' => 0]);
        $claimAnswer = $this->sandboxRunnerClientService->claimSession(self::RUNNER_ADDRESS, 'space-1', ['TZ' => 'UTC'], []);
        self::assertSame('s_1', $claimAnswer['sessionId']);
        self::assertSame('http://10.0.0.5:8080/v1/sessions', (string)$this->requestAt(0)->getUri());
        self::assertSame(['workspaceKey' => 'space-1', 'env' => ['TZ' => 'UTC']], $this->jsonBodyAt(0));

        $this->queueJson(200, ['status' => 'OK', 'exitCode' => 0, 'cwd' => '/workspace']);
        $execAnswer = $this->sandboxRunnerClientService->execute($this->buildHandle(), 'ls', 'default', 'work', 60, false);
        self::assertSame(0, $execAnswer['exitCode']);
        self::assertSame('/v1/sessions/s_1/exec', $this->requestAt(1)->getUri()->getPath());
        self::assertSame(['command' => 'ls', 'shell' => 'default', 'timeoutSeconds' => 60, 'cwd' => 'work'], $this->jsonBodyAt(1));
        self::assertSame(80, $this->history[1]['options']['timeout'], 'the call waits the command timeout plus the margin');
        self::assertSame(1.0, $this->history[1]['options']['connect_timeout']);
        self::assertSame('', $this->requestAt(1)->getHeaderLine('Authorization'), 'direct carries no token');
    }

    public function testContinueJobsFilesAndReleaseKeepTheirRoutes(): void
    {
        $this->queueJson(200, ['status' => 'OK']);
        $this->queueJson(200, ['jobId' => 'j1', 'state' => 'killed']);
        $this->queueJson(200, ['path' => 'a b.txt', 'size' => 2, 'sha256' => 'x']);
        $this->mockHandler->append(new Response(200, [], 'hi'));
        $this->queueJson(200, ['released' => true, 'durationMs' => 3]);

        $sandboxRunnerHandle = $this->buildHandle();
        $this->sandboxRunnerClientService->continueExec($sandboxRunnerHandle, 7, [['requestId' => 'r', 'ok' => true]], 30);
        $this->sandboxRunnerClientService->readJob($sandboxRunnerHandle, 'j1', true);
        $this->sandboxRunnerClientService->writeFileBytes($sandboxRunnerHandle, 'a b.txt', 'hi', '0644');
        self::assertSame('hi', $this->sandboxRunnerClientService->readFileBytesWithin($sandboxRunnerHandle, 'a b.txt', 3));
        $this->sandboxRunnerClientService->releaseSession($sandboxRunnerHandle);

        self::assertSame('POST /v1/sessions/s_1/execs/7/continue', $this->lineAt(0));
        self::assertSame(50, $this->history[0]['options']['timeout']);
        self::assertSame('DELETE /v1/sessions/s_1/jobs/j1', $this->lineAt(1));
        self::assertSame('PUT /v1/sessions/s_1/files/a%20b.txt', $this->lineAt(2));
        self::assertSame('2', $this->requestAt(2)->getHeaderLine('Content-Length'));
        self::assertSame('mode=0644', $this->requestAt(2)->getUri()->getQuery());
        self::assertSame('GET /v1/sessions/s_1/files/a%20b.txt', $this->lineAt(3));
        self::assertSame(3, $this->history[3]['options']['timeout']);
        self::assertSame('DELETE /v1/sessions/s_1', $this->lineAt(4));
    }

    public function testARefusalCarriesStatusCodeAndBody(): void
    {
        $this->mockHandler->append(new Response(413, [], (string)json_encode(['error' => 'QUOTA_EXCEEDED', 'message' => 'full', 'totalBytes' => 9, 'limitBytes' => 8])));
        try {
            $this->sandboxRunnerClientService->writeFileBytes($this->buildHandle(), 'big.bin', 'xx');
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(413, $sandboxRunnerException->runnerStatusCode);
            self::assertSame(SandboxRunnerException::QUOTA_EXCEEDED, $sandboxRunnerException->runnerErrorCode);
            self::assertSame(8, $sandboxRunnerException->runnerErrorBody['limitBytes']);
        }
        $this->mockHandler->append(new Response(404, [], (string)json_encode(['error' => 'SESSION_NOT_FOUND', 'message' => 'gone'])));
        try {
            $this->sandboxRunnerClientService->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertTrue($sandboxRunnerException->hasSessionEnded());
        }
        $this->mockHandler->append(new Response(503, ['Retry-After' => '2'], (string)json_encode(['error' => 'RUNNER_BUSY', 'message' => 'busy'])));
        try {
            $this->sandboxRunnerClientService->claimSession(self::RUNNER_ADDRESS, 'space-1', [], []);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::RUNNER_BUSY, $sandboxRunnerException->runnerErrorCode);
        }
    }

    public function testNoConnectionIsUnreachableAndACutAnswerIsNoAnswer(): void
    {
        $this->mockHandler->append(new ConnectException('refused', new Request('GET', '/')));
        try {
            $this->sandboxRunnerClientService->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::UNREACHABLE, $sandboxRunnerException->runnerErrorCode);
            self::assertTrue($sandboxRunnerException->isSessionGone());
        }
        $this->mockHandler->append(new RequestException('timeout', new Request('POST', '/'), null, null, ['connect_time' => 0.002]));
        try {
            $this->sandboxRunnerClientService->execute($this->buildHandle(), 'sleep 1', 'default', null, 5, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
            self::assertFalse($sandboxRunnerException->isSessionGone(), 'the runner may have acted: not repeated');
        }
    }

    public function testACachedSessionOf06IsADirectSession(): void
    {
        $sandboxSession = SandboxSession::fromArray(['workspaceKey' => 'space-1', 'sessionId' => 's_1', 'runnerAddress' => self::RUNNER_ADDRESS, 'poolName' => 'default']);
        $sandboxRunnerHandle = $sandboxSession->getRunnerHandle();
        self::assertSame(SandboxRunnerHandle::TRANSPORT_DIRECT, $sandboxRunnerHandle->transport);
        self::assertSame(self::RUNNER_ADDRESS, $sandboxRunnerHandle->getAddress());
        self::assertSame('s_1', $sandboxRunnerHandle->sandboxId);
        self::assertSame($sandboxRunnerHandle->toArray(), $sandboxSession->toArray()['runnerHandle']);
    }

    protected function buildHandle(): SandboxRunnerHandle
    {
        return SandboxRunnerHandle::forDirectSession(self::RUNNER_ADDRESS, 's_1');
    }

    /**
     * @param array<string, mixed> $data
     */
    protected function queueJson(int $status, array $data): void
    {
        $this->mockHandler->append(new Response($status, ['Content-Type' => 'application/json'], (string)json_encode($data)));
    }

    protected function requestAt(int $index): RequestInterface
    {
        return $this->history[$index]['request'];
    }

    protected function lineAt(int $index): string
    {
        return $this->requestAt($index)->getMethod() . ' ' . $this->requestAt($index)->getUri()->getPath();
    }

    /**
     * @return array<string, mixed>
     */
    protected function jsonBodyAt(int $index): array
    {
        return (array)json_decode((string)$this->requestAt($index)->getBody(), true);
    }
}
