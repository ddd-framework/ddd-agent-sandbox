<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Tests\AgentSandbox\Fakes\Service\FakeSandboxServiceHandler;
use DDD\Tests\AgentSandbox\Fakes\Service\TestableSandboxServiceRunnerTransportService;
use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Exception\RequestException;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\Psr7\PumpStream;
use GuzzleHttp\Psr7\Request;
use GuzzleHttp\Psr7\Response;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;
use RuntimeException;

/**
 * The `service` transport at the HTTP level (Guzzle mock handler): headers of both planes, create + restore with the
 * retries of a fresh pod, no capacity, a live sandbox of the key, token refresh, the control retry, and following a
 * command's events with heartbeats, gaps, cut connections, drive requests and `continue`.
 */
class SandboxServiceRunnerTransportTest extends TestCase
{
    protected const string SANDBOX_URL = FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_one';

    protected MockHandler $mockHandler;

    protected TestableSandboxServiceRunnerTransportService $transport;

    protected function setUp(): void
    {
        $this->mockHandler = new MockHandler();
        $this->transport = new TestableSandboxServiceRunnerTransportService($this->mockHandler);
    }

    // ---------------------------------------------------------------------------------------------------------------
    // create, restore, release, token
    // ---------------------------------------------------------------------------------------------------------------

    public function testACreateSendsTheKeyAndTheWaitAndTheRestoreTheToken(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueJson(200, ['restoredFiles' => 1, 'mode' => 'files']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', 'default', ['TZ' => 'UTC'], [['path' => 'a.txt', 'contentBase64' => base64_encode('a')]]);

        self::assertNotNull($sandboxRunnerClaim);
        $createRequest = $this->requestAt(0);
        self::assertSame('POST', $createRequest->getMethod());
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes', (string)$createRequest->getUri());
        self::assertSame(FakeSandboxServiceHandler::API_KEY, $createRequest->getHeaderLine('X-API-Key'));
        self::assertSame('gw-test', $createRequest->getHeaderLine('X-Gateway-Token'));
        self::assertSame('', $createRequest->getHeaderLine('Authorization'));
        self::assertSame(['workspaceKey' => 'space-1', 'waitSeconds' => 8, 'env' => ['TZ' => 'UTC']], $this->jsonBodyAt(0));
        self::assertSame(28, $this->transport->history[0]['options']['timeout'], 'the call waits the create wait plus the margin');

        $restoreRequest = $this->requestAt(1);
        self::assertSame(self::SANDBOX_URL . '/restore', (string)$restoreRequest->getUri());
        self::assertSame('Bearer tok_1', $restoreRequest->getHeaderLine('Authorization'));
        self::assertSame('gw-test', $restoreRequest->getHeaderLine('X-Gateway-Token'));
        self::assertSame('', $restoreRequest->getHeaderLine('X-API-Key'), 'the key never goes to the data plane');
        self::assertSame(['mode' => 'files', 'files' => [['path' => 'a.txt', 'contentBase64' => base64_encode('a')]]], $this->jsonBodyAt(1));

        $sandboxRunnerHandle = $sandboxRunnerClaim->getRunnerHandle();
        self::assertSame(SandboxRunnerHandle::TRANSPORT_SERVICE, $sandboxRunnerHandle->transport);
        self::assertSame('sbx_one', $sandboxRunnerHandle->sandboxId);
        self::assertSame(self::SANDBOX_URL, $sandboxRunnerHandle->url);
        self::assertSame('tok_1', $sandboxRunnerHandle->token);
        self::assertSame(strtotime('2030-01-01T00:00:00Z'), $sandboxRunnerHandle->tokenExpiresAt);
        self::assertSame('sbx_one', $sandboxRunnerClaim->sessionId);
        self::assertSame(1, $sandboxRunnerClaim->restoredFiles);
        self::assertArrayNotHasKey('token', $sandboxRunnerClaim->claimAnswer, 'the token is not kept in the claim answer');
    }

    public function testADriveCreateRestoresTheDriveBlockAndAnswersTheDrivePart(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueJson(200, ['restoredFiles' => 0, 'mode' => 'drive', 'transfer' => 'proxy', 'drive' => ['cursor' => 4]]);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-2', 'reports', [], [], ['spaceId' => 9, 'entries' => []]);

        self::assertSame('reports', $this->jsonBodyAt(0)['pool'], 'a named pool of the rules is asked for');
        self::assertSame(['mode' => 'drive', 'drive' => ['spaceId' => 9, 'entries' => []]], $this->jsonBodyAt(1));
        self::assertSame(['cursor' => 4], $sandboxRunnerClaim->claimAnswer['drive']);
        self::assertSame('proxy', $sandboxRunnerClaim->claimAnswer['transfer']);
        self::assertSame('sbx_one', $sandboxRunnerClaim->claimAnswer['sessionId']);
    }

    public function testNoCapacityAndTheTenantQuotaAnswerNull(): void
    {
        $this->queueError(503, SandboxRunnerException::CAPACITY_EXHAUSTED, ['Retry-After' => '2']);
        self::assertNull($this->transport->createSandbox('space-1', null, [], []));
        $this->queueError(429, SandboxRunnerException::TENANT_QUOTA_EXCEEDED);
        self::assertNull($this->transport->createSandbox('space-1', null, [], []));
    }

    public function testALiveSandboxOfTheKeyIsAttachedWithoutReleaseOrRestore(): void
    {
        $this->queueJson(200, ['created' => false, 'restoreState' => 'done'] + $this->buildCreateAnswer('sbx_live'));

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], [['path' => 'a.txt', 'contentBase64' => '']]);

        self::assertTrue($sandboxRunnerClaim->isAttached);
        self::assertFalse($sandboxRunnerClaim->isSelfCreated, 'never released for an own failure');
        self::assertSame('sbx_live', $sandboxRunnerClaim->sessionId);
        self::assertSame('tok_1', $sandboxRunnerClaim->getRunnerHandle()->token);
        self::assertSame(0, $sandboxRunnerClaim->restoredFiles);
        self::assertArrayNotHasKey('token', $sandboxRunnerClaim->claimAnswer);
        self::assertCount(1, $this->transport->history, 'no release, no restore');
    }

    public function testAnAttachWithoutTokenFetchesOne(): void
    {
        $createAnswer = ['created' => false, 'restoreState' => 'done'] + $this->buildCreateAnswer('sbx_live');
        unset($createAnswer['token'], $createAnswer['tokenExpiresAt']);
        $this->queueJson(200, $createAnswer);
        $this->queueJson(200, ['token' => 'tok_fetched', 'tokenExpiresAt' => '2030-01-01T00:00:00Z']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertTrue($sandboxRunnerClaim->isAttached);
        self::assertSame('tok_fetched', $sandboxRunnerClaim->getRunnerHandle()->token);
        self::assertCount(2, $this->transport->history);
        self::assertSame('POST', $this->requestAt(1)->getMethod());
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_live/token', (string)$this->requestAt(1)->getUri());
    }

    public function testARestoreAnsweredAlreadyRestoredReadsTheStateAndAttachesWhenDone(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueError(409, 'ALREADY_RESTORED');
        $this->queueJson(200, ['sandboxId' => 'sbx_one', 'restoreState' => 'done']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertTrue($sandboxRunnerClaim->isAttached);
        self::assertSame('sbx_one', $sandboxRunnerClaim->sessionId);
        self::assertSame(['POST /v1/sandboxes', 'POST /v1/sandboxes/sbx_one/restore', 'GET /v1/sandboxes/sbx_one'], $this->findRequestLines(), 'the state is read, nothing released');
    }

    public function testTheRestoreOfAFreshPodIsRetriedWhileNothingWasSent(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueError(503, SandboxRunnerException::UNAVAILABLE);
        $this->mockHandler->append(new ConnectException('refused', new Request('POST', self::SANDBOX_URL . '/restore')));
        $this->queueJson(200, ['restoredFiles' => 0]);

        self::assertNotNull($this->transport->createSandbox('space-1', null, [], []));
        self::assertSame([250, 500], $this->transport->pausesMilliseconds);
    }

    public function testARefusedRestoreReleasesTheSandboxAndIsThrown(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueError(400, 'PATH_REFUSED');
        $this->queueJson(200, ['released' => true]);
        try {
            $this->transport->createSandbox('space-1', null, [], [['path' => '../x', 'contentBase64' => '']]);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame('PATH_REFUSED', $sandboxRunnerException->runnerErrorCode);
        }
        self::assertSame('DELETE', $this->requestAt(2)->getMethod());
        self::assertSame([], $this->transport->pausesMilliseconds, 'a refusal is not repeated');
    }

    public function testAControlCallThatNeverConnectedIsRepeatedOnce(): void
    {
        $this->mockHandler->append(new ConnectException('refused', new Request('DELETE', '/')));
        $this->queueJson(200, ['released' => true, 'durationMs' => 2]);
        self::assertSame(['released' => true, 'durationMs' => 2], $this->transport->releaseSession($this->buildHandle()));
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_one', (string)$this->requestAt(1)->getUri());

        $this->mockHandler->append(new ConnectException('refused', new Request('DELETE', '/')));
        $this->mockHandler->append(new ConnectException('refused', new Request('DELETE', '/')));
        try {
            $this->transport->releaseSession($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::UNREACHABLE, $sandboxRunnerException->runnerErrorCode, 'repeated once, then thrown');
        }
        self::assertCount(4, $this->transport->history);
    }

    public function testAnExpiredTokenIsRefreshedOnceAndTheCallRepeated(): void
    {
        $sandboxRunnerHandle = $this->buildHandle();
        $this->queueError(401, SandboxRunnerException::TOKEN_EXPIRED);
        $this->queueJson(200, ['token' => 'tok_2', 'tokenExpiresAt' => '2030-06-01T00:00:00Z']);
        $this->mockHandler->append(new Response(200, [], 'bytes'));

        self::assertSame('bytes', $this->transport->readFileBytes($sandboxRunnerHandle, 'out/a b.txt', 5));

        self::assertSame(self::SANDBOX_URL . '/files/out/a%20b.txt', (string)$this->requestAt(0)->getUri());
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_one/token', (string)$this->requestAt(1)->getUri());
        self::assertSame(FakeSandboxServiceHandler::API_KEY, $this->requestAt(1)->getHeaderLine('X-API-Key'));
        self::assertSame('Bearer tok_2', $this->requestAt(2)->getHeaderLine('Authorization'));
        self::assertSame('tok_2', $sandboxRunnerHandle->token, 'the handle carries the new token');
        self::assertSame(strtotime('2030-06-01T00:00:00Z'), $sandboxRunnerHandle->tokenExpiresAt);
    }

    public function testASecondExpiredAnswerIsThrown(): void
    {
        $this->queueError(401, SandboxRunnerException::TOKEN_EXPIRED);
        $this->queueJson(200, ['token' => 'tok_2', 'tokenExpiresAt' => '2030-06-01T00:00:00Z']);
        $this->queueError(401, SandboxRunnerException::TOKEN_EXPIRED);
        try {
            $this->transport->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::TOKEN_EXPIRED, $sandboxRunnerException->runnerErrorCode);
        }
        self::assertCount(3, $this->transport->history, 'one refresh only');
    }

    public function testAnInvalidTokenIsRefreshedOnceAndASecondRefusalIsThrown(): void
    {
        // a signing key rotated away: a fresh token works
        $sandboxRunnerHandle = $this->buildHandle();
        $this->queueError(401, SandboxRunnerException::TOKEN_INVALID);
        $this->queueJson(200, ['token' => 'tok_2', 'tokenExpiresAt' => '2030-06-01T00:00:00Z']);
        $this->queueJson(200, ['files' => []]);
        self::assertSame(['files' => []], $this->transport->readManifest($sandboxRunnerHandle));
        self::assertSame('Bearer tok_2', $this->requestAt(2)->getHeaderLine('Authorization'));

        // a revoked generation refuses the fresh token too: thrown after one refresh
        $this->queueError(401, SandboxRunnerException::TOKEN_INVALID);
        $this->queueJson(200, ['token' => 'tok_3', 'tokenExpiresAt' => '2030-06-01T00:00:00Z']);
        $this->queueError(401, SandboxRunnerException::TOKEN_INVALID);
        try {
            $this->transport->readManifest($sandboxRunnerHandle);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::TOKEN_INVALID, $sandboxRunnerException->runnerErrorCode);
        }
        self::assertCount(6, $this->transport->history, 'one refresh per call');
    }

    public function testATokenOfAGoneSandboxCannotBeRefreshed(): void
    {
        $sandboxRunnerHandle = $this->buildHandle();
        $sandboxRunnerHandle->tokenExpiresAt = time() + 10;
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->readManifest($sandboxRunnerHandle);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertTrue($sandboxRunnerException->hasSessionEnded());
            self::assertTrue($sandboxRunnerException->isSessionGone());
        }
        self::assertCount(1, $this->transport->history, 'only the refresh was asked');
    }

    public function testAFileWriteIsARawPutWithItsLength(): void
    {
        $this->queueJson(200, ['path' => 'out/a.txt', 'size' => 3, 'sha256' => hash('sha256', 'abc')]);
        $this->transport->writeFileBytes($this->buildHandle(), 'out/a.txt', 'abc', '0644', '2026-12-03T10:00:00Z');
        $putRequest = $this->requestAt(0);
        self::assertSame('PUT', $putRequest->getMethod());
        self::assertSame('3', $putRequest->getHeaderLine('Content-Length'));
        self::assertSame('abc', (string)$putRequest->getBody());
        self::assertSame('mode=0644&mtime=2026-12-03T10%3A00%3A00Z', $putRequest->getUri()->getQuery());
    }

    public function testTheSandboxListFollowsItsCursor(): void
    {
        $this->queueJson(200, ['sandboxes' => [['sandboxId' => 'sbx_a', 'workspaceKey' => 'space-1']], 'nextCursor' => 'c2']);
        $this->queueJson(200, ['sandboxes' => [['sandboxId' => 'sbx_b', 'workspaceKey' => 'space-2', 'url' => '/v1/sandboxes/sbx_b']]]);

        $sandboxEntries = $this->transport->listSandboxes();

        self::assertSame(['sbx_a', 'sbx_b'], array_column($sandboxEntries, 'sandboxId'));
        self::assertSame('limit=200&cursor=c2', $this->requestAt(1)->getUri()->getQuery());
        $listedHandle = $this->transport->buildHandleOfListedSandbox($sandboxEntries[1]);
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_b', $listedHandle->url, 'a path is resolved against the service URL');
        self::assertNull($listedHandle->token, 'the first data call fetches a token');
    }

    public function testTheInspectReadsGoToTheControlPlane(): void
    {
        $this->queueJson(200, ['execs' => []]);
        $this->queueJson(200, ['history' => []]);
        $this->queueJson(200, ['events' => []]);
        self::assertSame([], $this->transport->findRecentExecs($this->buildHandle(), 500));
        self::assertSame([], $this->transport->findRecentExecs($this->buildHandle(), 5));
        self::assertSame([], $this->transport->findSessionEvents($this->buildHandle(), 10));
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_one/history?limit=100', (string)$this->requestAt(0)->getUri());
        self::assertSame(FakeSandboxServiceHandler::API_KEY, $this->requestAt(2)->getHeaderLine('X-API-Key'));
    }

    // ---------------------------------------------------------------------------------------------------------------
    // execs and events
    // ---------------------------------------------------------------------------------------------------------------

    public function testAShortCommandComesBackFinishedInTheStartAnswer(): void
    {
        $this->queueJson(201, ['execId' => 'x_1', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 0, 'cwd' => '/workspace/work']]);

        $execAnswer = $this->transport->execute($this->buildHandle(), 'ls', 'default', 'work', 60, false);

        self::assertSame(['status' => 'OK', 'exitCode' => 0, 'cwd' => '/workspace/work', 'execId' => 'x_1'], $execAnswer);
        $startBody = $this->jsonBodyAt(0);
        self::assertMatchesRegularExpression('/^[A-Za-z0-9_-]{1,64}$/', $startBody['clientExecId']);
        unset($startBody['clientExecId']);
        self::assertSame(['command' => 'ls', 'shell' => 'default', 'timeoutSeconds' => 60, 'waitSeconds' => 8, 'cwd' => 'work'], $startBody);
        self::assertSame(self::SANDBOX_URL . '/execs', (string)$this->requestAt(0)->getUri());
    }

    public function testALongCommandIsFollowedWithHeartbeatsAndTheOutputListenerSeesTheLines(): void
    {
        $this->queueJson(201, ['execId' => 'x_7', 'state' => 'running']);
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 1, 'data' => "one\n"],
            ['type' => 'heartbeat', 't' => '2026-12-03T18:00:10Z'],
            ['type' => 'stderr', 'seq' => 2, 'dataBase64' => base64_encode("warn\n")],
            ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 2],
        ]);
        $this->queueEvents([
            ['type' => 'heartbeat', 't' => '2026-12-03T18:00:20Z'],
            ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 2],
        ]);
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 3, 'data' => "two\n"],
            ['type' => 'exit', 'seq' => 4, 'result' => ['status' => 'OK', 'exitCode' => 3]],
            ['type' => 'end', 'reason' => 'exit', 'next' => 4],
        ]);
        $outputLines = [];

        $execAnswer = $this->transport->execute($this->buildHandle(), 'make', 'default', null, 120, false, static function (string $stream, string $text) use (&$outputLines): void {
            $outputLines[] = $stream . ':' . $text;
        });

        self::assertSame(3, $execAnswer['exitCode']);
        self::assertSame('x_7', $execAnswer['execId']);
        self::assertSame(["stdout:one\n", "stderr:warn\n", "stdout:two\n"], $outputLines);
        self::assertSame('after=0&waitSeconds=8', $this->requestAt(1)->getUri()->getQuery());
        self::assertSame('after=2&waitSeconds=8', $this->requestAt(2)->getUri()->getQuery());
        self::assertSame('after=2&waitSeconds=8', $this->requestAt(3)->getUri()->getQuery());
        self::assertSame(23, $this->transport->history[1]['options']['timeout'], 'each events call waits at most waitSeconds plus a margin');
        self::assertTrue($this->transport->history[1]['options']['stream']);
        self::assertSame([], $this->transport->pausesMilliseconds);
    }

    public function testACutConnectionIsResumedFromTheCursorWithoutRepeatingLines(): void
    {
        $this->queueJson(201, ['execId' => 'x_2', 'state' => 'running']);
        // the connection breaks in the middle of the second line
        $this->queueRawEvents(json_encode(['type' => 'stdout', 'seq' => 1, 'data' => 'a']) . "\n" . '{"type":"stdout","se');
        // the stream throws while reading (connection reset)
        $this->mockHandler->append(new Response(200, ['Content-Type' => 'application/x-ndjson'], $this->buildBrokenStream(json_encode(['type' => 'stdout', 'seq' => 2, 'data' => 'b']) . "\n")));
        // the service repeats from the cursor; seq 2 again is skipped
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 2, 'data' => 'b'],
            ['type' => 'stdout', 'seq' => 3, 'data' => 'c'],
            ['type' => 'exit', 'seq' => 4, 'result' => ['status' => 'OK', 'exitCode' => 0]],
        ]);
        $outputText = '';

        $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false, static function (string $stream, string $text) use (&$outputText): void {
            $outputText .= $text;
        });

        self::assertSame('abc', $outputText);
        self::assertSame('after=1&waitSeconds=8', $this->requestAt(2)->getUri()->getQuery());
        self::assertSame('after=2&waitSeconds=8', $this->requestAt(3)->getUri()->getQuery());
    }

    public function testAFailedEventsCallIsAskedAgainWithAGrowingPause(): void
    {
        $this->queueJson(201, ['execId' => 'x_3', 'state' => 'running']);
        $this->mockHandler->append(new Response(502, [], 'bad gateway'));
        $this->mockHandler->append(new ConnectException('reset', new Request('GET', '/'), null, ['connect_time' => 0.01]));
        $this->queueEvents([['type' => 'exit', 'seq' => 1, 'result' => ['status' => 'OK', 'exitCode' => 0]]]);

        $execAnswer = $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false);

        self::assertSame(0, $execAnswer['exitCode']);
        self::assertSame([250, 500], $this->transport->pausesMilliseconds);
    }

    public function testAGapMovesTheCursorAndTellsTheListener(): void
    {
        $this->queueJson(201, ['execId' => 'x_4', 'state' => 'running']);
        $this->queueEvents([
            ['type' => 'gap', 'from' => 1, 'to' => 40, 'droppedBytes' => 2097152],
            ['type' => 'stdout', 'seq' => 41, 'data' => 'tail'],
            ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 41],
        ]);
        $this->queueEvents([['type' => 'exit', 'seq' => 42, 'result' => ['status' => 'OK', 'exitCode' => 0, 'spillPath' => '.runner/out-4.log']]]);
        $outputLines = [];

        $execAnswer = $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false, static function (string $stream, string $text) use (&$outputLines): void {
            $outputLines[] = $stream;
        });

        self::assertSame('.runner/out-4.log', $execAnswer['spillPath']);
        self::assertSame(['gap', 'stdout'], $outputLines);
        self::assertSame('after=41&waitSeconds=8', $this->requestAt(2)->getUri()->getQuery());
    }

    public function testADriveRequestPausesTheFollowAndContinueResumesFromTheSameCursor(): void
    {
        $this->queueJson(201, ['execId' => 'x_5', 'state' => 'running']);
        $driveRequest = ['requestId' => 'r1', 'verb' => 'commit', 'payload' => ['message' => 'save']];
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 1, 'data' => 'committing'],
            ['type' => 'request', 'seq' => 2, 'kind' => 'drive', 'requests' => [$driveRequest], 'deadline' => '2026-12-03T18:05:00Z'],
        ]);

        $pausedAnswer = $this->transport->execute($this->buildHandle(), 'drive commit -m save', 'default', null, 60, false);

        self::assertSame('DRIVE_REQUESTS', $pausedAnswer['status']);
        self::assertSame('x_5', $pausedAnswer['execId']);
        self::assertSame([$driveRequest], $pausedAnswer['driveRequests']);
        self::assertSame('x_5', SandboxDriveWorkspaceStoreService::findExecReference($pausedAnswer), 'the drive store names the exec id in continue');

        $this->queueJson(202, ['state' => 'running']);
        $this->queueEvents([
            ['type' => 'resumed', 'seq' => 3],
            ['type' => 'exit', 'seq' => 4, 'result' => ['status' => 'OK', 'exitCode' => 0]],
        ]);

        $finalAnswer = $this->transport->continueExec($this->buildHandle(), 'x_5', [['requestId' => 'r1', 'ok' => true]], 60);

        self::assertSame(0, $finalAnswer['exitCode']);
        self::assertSame(self::SANDBOX_URL . '/execs/x_5/continue', (string)$this->requestAt(2)->getUri());
        self::assertSame(['responses' => [['requestId' => 'r1', 'ok' => true]]], $this->jsonBodyAt(2));
        self::assertSame('after=2&waitSeconds=8', $this->requestAt(3)->getUri()->getQuery(), 'resumed after the request');
    }

    public function testAPausedStartAnswerFollowsTheEventsToTheRequestAndAnAnsweredRequestIsNotHandedOutAgain(): void
    {
        $sandboxRunnerHandle = $this->buildHandle();
        $driveRequest = ['requestId' => 'r9', 'verb' => 'pull', 'payload' => []];
        $this->queueJson(201, ['execId' => 'x_6', 'state' => 'paused', 'requests' => [$driveRequest]]);
        $this->queueEvents([['type' => 'request', 'seq' => 1, 'kind' => 'drive', 'requests' => [$driveRequest]]]);

        $pausedAnswer = $this->transport->execute($sandboxRunnerHandle, 'drive pull', 'default', null, 60, false);
        self::assertSame('DRIVE_REQUESTS', $pausedAnswer['status']);

        // a second process continues without the cursor: the old request comes again and is skipped
        $otherTransport = new TestableSandboxServiceRunnerTransportService($this->mockHandler);
        $this->queueJson(202, ['state' => 'running']);
        $this->queueEvents([
            ['type' => 'request', 'seq' => 1, 'kind' => 'drive', 'requests' => [$driveRequest]],
            ['type' => 'resumed', 'seq' => 2],
            ['type' => 'exit', 'seq' => 3, 'result' => ['status' => 'OK', 'exitCode' => 0]],
        ]);
        self::assertSame(0, $otherTransport->continueExec($sandboxRunnerHandle, 'x_6', [['requestId' => 'r9', 'ok' => true]], 60)['exitCode']);
    }

    public function testAnEndWithReasonExitReadsTheResult(): void
    {
        $this->queueJson(201, ['execId' => 'x_8', 'state' => 'running']);
        $this->queueEvents([['type' => 'end', 'reason' => 'exit', 'next' => 9]]);
        $this->queueJson(200, ['execId' => 'x_8', 'state' => 'finished', 'result' => ['status' => 'TIMED_OUT', 'exitCode' => null, 'timedOut' => true]]);

        $execAnswer = $this->transport->execute($this->buildHandle(), 'sleep 999', 'default', null, 5, false);

        self::assertSame('TIMED_OUT', $execAnswer['status']);
        self::assertSame(self::SANDBOX_URL . '/execs/x_8', (string)$this->requestAt(2)->getUri());
    }

    public function testEventsCallsThatBringNothingGiveUpAsNoAnswer(): void
    {
        $this->queueJson(201, ['execId' => 'x_9', 'state' => 'running']);
        for ($callIndex = 0; $callIndex < 40; $callIndex++) {
            $this->queueRawEvents('');
        }
        try {
            $this->transport->execute($this->buildHandle(), 'job', 'default', null, 600, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
            self::assertFalse($sandboxRunnerException->isSessionGone(), 'never repeated: the command may have run');
        }
        // pauses 0.25, 0.5, 1, 2, 4, then 4 s each until the first failed call is 60 s ago
        self::assertSame([250, 500, 1000, 2000, 4000], array_slice($this->transport->pausesMilliseconds, 0, 5));
        self::assertGreaterThanOrEqual(60000, array_sum($this->transport->pausesMilliseconds), 'not before the first failed call is 60 s ago');
        self::assertLessThan(64000, array_sum($this->transport->pausesMilliseconds), 'at the first call past the 60 s, no pause more');
        self::assertSame(4000, max($this->transport->pausesMilliseconds));
    }

    public function testAServiceThatIsUnreachableForHalfAMinuteIsWaitedForAndTheCommandIsNotLost(): void
    {
        // the broker pod is replaced while the command runs: 30 s without an endpoint (each call waits its 1 s connect
        // timeout), then the new pod answers from the cursor
        $this->transport->secondsPerCall = 1.0;
        $this->queueJson(201, ['execId' => 'x_14', 'state' => 'running']);
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 1, 'data' => 'one '],
            ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 1],
        ]);
        $failedCalls = 0;
        for ($callIndex = 0; $callIndex < 40; $callIndex++) {
            $this->mockHandler->append(function (RequestInterface $request) use (&$failedCalls) {
                return $this->failUntilClock($request, $failedCalls);
            });
        }
        $this->outageEndsAt = $this->transport->clockSeconds + 32;
        $outputText = '';

        $execAnswer = $this->transport->execute($this->buildHandle(), 'job', 'default', null, 120, false, static function (string $stream, string $text) use (&$outputText): void {
            $outputText .= $text;
        });

        self::assertSame(0, $execAnswer['exitCode']);
        self::assertSame('one two', $outputText, 'every line once, the one before the outage and the one after');
        self::assertGreaterThan(6, $failedCalls, 'more failed calls than the count limit alone allowed (before: give-up after 6)');
        $lastRequest = $this->transport->history[count($this->transport->history) - 1]['request'];
        self::assertSame('after=1&waitSeconds=8', $lastRequest->getUri()->getQuery(), 'resumed from the cursor');
    }

    /** @var float the fake clock moment the simulated outage of a test ends */
    protected float $outageEndsAt = 0.0;

    /**
     * One events call during a simulated outage: never connected while the fake clock is before the end, then the
     * rest of the command.
     *
     * @param RequestInterface $request
     * @param int $failedCalls
     * @return Response
     */
    protected function failUntilClock(RequestInterface $request, int &$failedCalls): Response
    {
        if ($this->transport->clockSeconds < $this->outageEndsAt) {
            $failedCalls++;
            throw new ConnectException('no endpoint', $request);
        }
        $lines = [
            json_encode(['type' => 'stdout', 'seq' => 2, 'data' => 'two']),
            json_encode(['type' => 'exit', 'seq' => 3, 'result' => ['status' => 'OK', 'exitCode' => 0]]),
        ];
        return new Response(200, ['Content-Type' => 'application/x-ndjson'], implode("\n", $lines) . "\n");
    }

    public function testASandboxThatEndsWhileTheCommandRunsIsNoAnswer(): void
    {
        $this->queueJson(201, ['execId' => 'x_10', 'state' => 'running']);
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
            self::assertSame(410, $sandboxRunnerException->runnerStatusCode);
        }
    }

    public function testAGoneSandboxAtTheStartIsGoneForTheCaller(): void
    {
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->execute($this->buildHandle(), 'ls', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertTrue($sandboxRunnerException->isSessionGone(), 'create again and restore');
        }
    }

    // ---------------------------------------------------------------------------------------------------------------
    // background jobs
    // ---------------------------------------------------------------------------------------------------------------

    public function testABackgroundCommandIsAJobWhoseViewIsBuiltFromTheResult(): void
    {
        $this->queueJson(201, ['execId' => 'x_11', 'state' => 'running']);
        self::assertSame(['jobId' => 'x_11', 'state' => 'running'], $this->transport->execute($this->buildHandle(), 'long', 'default', null, 1800, true));
        self::assertSame(0, $this->jsonBodyAt(0)['waitSeconds']);
        self::assertTrue($this->jsonBodyAt(0)['background']);

        $this->queueJson(200, ['execId' => 'x_11', 'state' => 'running', 'background' => true, 'startedAt' => '2026-12-03T18:00:00Z']);
        self::assertSame('running', $this->transport->readJob($this->buildHandle(), 'x_11', false)['state']);

        $this->queueJson(200, ['execId' => 'x_11', 'state' => 'finished', 'result' => ['status' => 'QUOTA_EXCEEDED', 'exitCode' => 137, 'quota' => ['limitBytes' => 10]]]);
        $jobView = $this->transport->readJob($this->buildHandle(), 'x_11', false);
        self::assertSame('quotaExceeded', $jobView['state']);
        self::assertSame('x_11', $jobView['jobId']);
        self::assertSame(['limitBytes' => 10], $jobView['quota']);
    }

    public function testKillingAJobPostsKillAndAnUnknownJobIsJobNotFound(): void
    {
        $this->queueJson(200, ['execId' => 'x_12', 'state' => 'finished', 'result' => ['status' => 'KILLED', 'exitCode' => null]]);
        self::assertSame('killed', $this->transport->readJob($this->buildHandle(), 'x_12', true)['state']);
        self::assertSame(self::SANDBOX_URL . '/execs/x_12/kill', (string)$this->requestAt(0)->getUri());
        self::assertSame(['signal' => 'KILL'], $this->jsonBodyAt(0));

        $this->queueError(404, SandboxRunnerException::EXEC_NOT_FOUND);
        try {
            $this->transport->readJob($this->buildHandle(), 'x_404', false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::JOB_NOT_FOUND, $sandboxRunnerException->runnerErrorCode);
        }
    }

    // ---------------------------------------------------------------------------------------------------------------
    // review fixes 0.7 (idempotent starts and continues, restore state, outcome codes, redirects, rate limit, result read, state maps)
    // ---------------------------------------------------------------------------------------------------------------

    public function testARedirectIsNeverFollowedSoNoOtherOriginGetsTheCredentials(): void
    {
        $this->mockHandler->append(new Response(302, ['Location' => 'https://login.example/steal'], ''));
        $this->queueJson(200, ['released' => true]);
        try {
            $this->transport->releaseSession($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame('HTTP_302', $sandboxRunnerException->runnerErrorCode);
        }
        self::assertCount(1, $this->transport->history, 'the second origin saw no request (no API key, no gateway header)');
        self::assertFalse($this->transport->history[0]['options']['allow_redirects']);
    }

    public function testAFailureAfterSendingWithoutTransferFactsIsNoAnswerNotUnreachable(): void
    {
        // e.g. the stream handler fails while reading the answer: no connect_time, but the request went out
        $this->mockHandler->append(new RequestException('connection reset', new Request('GET', self::SANDBOX_URL . '/manifest')));
        try {
            $this->transport->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
            self::assertFalse($sandboxRunnerException->isSessionGone(), 'never repeated as "not sent"');
        }
        // a connection that never opened stays UNREACHABLE
        $this->mockHandler->append(new ConnectException('refused', new Request('GET', self::SANDBOX_URL . '/manifest')));
        try {
            $this->transport->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::UNREACHABLE, $sandboxRunnerException->runnerErrorCode);
        }
    }

    public function testAnUnclearRestoreOfAnOwnSandboxReadsTheStateAndKeepsItWhenDone(): void
    {
        // the restore succeeded, its answer was replaced by a gateway 502: no release (another process may attach)
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->mockHandler->append(new Response(502, [], 'bad gateway'));
        $this->queueJson(200, ['sandboxId' => 'sbx_one', 'restoreState' => 'done']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertFalse($sandboxRunnerClaim->isAttached, 'the own restore: the caller uploads the large files and finishes the claim');
        self::assertTrue($sandboxRunnerClaim->isSelfCreated);
        self::assertTrue($sandboxRunnerClaim->claimAnswer['restoreAnswerLost']);
        self::assertSame(['POST /v1/sandboxes', 'POST /v1/sandboxes/sbx_one/restore', 'GET /v1/sandboxes/sbx_one'], $this->findRequestLines());
        self::assertSame([], $this->transport->pausesMilliseconds, 'a 502 without the edge code is not repeated as "not sent"');
    }

    public function testAnUnclearRestoreThatNeverRanIsRestoredAgain(): void
    {
        $this->queueJson(201, $this->buildCreateAnswer());
        $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        $this->queueJson(200, ['sandboxId' => 'sbx_one', 'restoreState' => 'none']);
        $this->queueJson(200, ['restoredFiles' => 2, 'mode' => 'files']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertFalse($sandboxRunnerClaim->isAttached);
        self::assertSame(2, $sandboxRunnerClaim->restoredFiles);
        self::assertNotContains('DELETE /v1/sandboxes/sbx_one', $this->findRequestLines());
    }

    public function testALiveSandboxThatWasNeverRestoredIsRestoredHereAndNeverReleased(): void
    {
        // a process ended between create and restore: the next create answers created: false, restoreState none
        $this->queueJson(200, ['created' => false, 'restoreState' => 'none'] + $this->buildCreateAnswer('sbx_orphan'));
        $this->queueJson(200, ['restoredFiles' => 1, 'mode' => 'files']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], [['path' => 'a.txt', 'contentBase64' => base64_encode('a')]]);

        self::assertFalse($sandboxRunnerClaim->isAttached, 'restored here: the caller uploads the large files too');
        self::assertFalse($sandboxRunnerClaim->isSelfCreated, 'but it is never released for an own failure');
        self::assertSame(1, $sandboxRunnerClaim->restoredFiles);
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/sbx_orphan/restore', (string)$this->requestAt(1)->getUri());

        // a refused restore of such a sandbox is thrown without a release
        $this->queueJson(200, ['created' => false, 'restoreState' => 'none'] + $this->buildCreateAnswer('sbx_orphan'));
        $this->queueError(400, 'PATH_REFUSED');
        try {
            $this->transport->createSandbox('space-1', null, [], [['path' => '../x', 'contentBase64' => '']]);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame('PATH_REFUSED', $sandboxRunnerException->runnerErrorCode);
        }
        self::assertNotContains('DELETE /v1/sandboxes/sbx_orphan', $this->findRequestLines());
    }

    public function testALiveSandboxWhoseRestoreRunsIsWaitedForEverySecondThenAttached(): void
    {
        $this->queueJson(200, ['created' => false, 'restoreState' => 'running'] + $this->buildCreateAnswer('sbx_busy'));
        $this->queueJson(200, ['sandboxId' => 'sbx_busy', 'restoreState' => 'running']);
        $this->queueJson(200, ['sandboxId' => 'sbx_busy', 'restoreState' => 'done']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertTrue($sandboxRunnerClaim->isAttached);
        self::assertSame([1000, 1000], $this->transport->pausesMilliseconds);
        self::assertSame(['POST /v1/sandboxes', 'GET /v1/sandboxes/sbx_busy', 'GET /v1/sandboxes/sbx_busy'], $this->findRequestLines(), 'no restore of its own, no release');
    }

    public function testARestoreThatRunsLongerThanSixtySecondsIsAnErrorWithoutRelease(): void
    {
        $this->queueJson(200, ['created' => false, 'restoreState' => 'running'] + $this->buildCreateAnswer('sbx_busy'));
        for ($pollIndex = 0; $pollIndex < 70; $pollIndex++) {
            $this->queueJson(200, ['sandboxId' => 'sbx_busy', 'restoreState' => 'running']);
        }
        try {
            $this->transport->createSandbox('space-1', null, [], []);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NOT_RESTORED, $sandboxRunnerException->runnerErrorCode);
        }
        self::assertSame(60, count($this->transport->pausesMilliseconds));
        self::assertNotContains('DELETE /v1/sandboxes/sbx_busy', $this->findRequestLines());
    }

    public function testACreateIsAskedAgainWhileTheBrokerIsNotReadyOrItsOutcomeIsOpen(): void
    {
        // a broker right after its start answers 503 UNAVAILABLE + Retry-After until it polled its runners
        $this->queueError(503, SandboxRunnerException::UNAVAILABLE, ['Retry-After' => '2']);
        // an open outcome: the sandbox may exist; the repeat finds it by its key (created: false, not restored yet)
        $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        $this->queueJson(200, ['created' => false, 'restoreState' => 'none'] + $this->buildCreateAnswer());
        $this->queueJson(200, ['restoredFiles' => 0, 'mode' => 'files']);

        $sandboxRunnerClaim = $this->transport->createSandbox('space-1', null, [], []);

        self::assertFalse($sandboxRunnerClaim->isAttached);
        self::assertFalse($sandboxRunnerClaim->isSelfCreated, 'found by its key: never released for an own failure');
        self::assertSame([2000, 500], $this->transport->pausesMilliseconds);
        self::assertSame(['POST /v1/sandboxes', 'POST /v1/sandboxes', 'POST /v1/sandboxes', 'POST /v1/sandboxes/sbx_one/restore'], $this->findRequestLines());
    }

    public function testAnUnclearStartIsRepeatedWithTheSameClientExecIdAndTheNextStartGetsANewOne(): void
    {
        $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        $this->mockHandler->append(new ConnectException('reset', new Request('POST', '/'), null, ['connect_time' => 0.01]));
        $this->queueJson(200, ['execId' => 'x_1', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 0]]);

        self::assertSame(0, $this->transport->execute($this->buildHandle(), 'make', 'default', null, 60, false)['exitCode']);

        $firstId = $this->jsonBodyAt(0)['clientExecId'];
        self::assertSame($firstId, $this->jsonBodyAt(1)['clientExecId']);
        self::assertSame($firstId, $this->jsonBodyAt(2)['clientExecId'], 'the runner starts it once and answers the repeat with the first view');
        self::assertSame([250, 500], $this->transport->pausesMilliseconds);

        $this->queueJson(201, ['execId' => 'x_2', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 0]]);
        $this->transport->execute($this->buildHandle(), 'ls', 'default', null, 60, false);
        self::assertNotSame($firstId, $this->jsonBodyAt(3)['clientExecId']);
    }

    public function testAStartThatIsNeverSentGivesUpAfterTheOutageWindowAsUnavailable(): void
    {
        $this->transport->secondsPerCall = 1.0;
        for ($callIndex = 0; $callIndex < 40; $callIndex++) {
            $this->mockHandler->append(new ConnectException('no endpoint', new Request('POST', '/')));
        }
        try {
            $this->transport->execute($this->buildHandle(), 'make', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::UNAVAILABLE, $sandboxRunnerException->runnerErrorCode, 'nothing ran, and no new sandbox is created for it');
            self::assertFalse($sandboxRunnerException->isSessionGone());
        }
        self::assertGreaterThan(6, count($this->transport->history), 'waited over the window, not once');
    }

    public function testAStartWhoseOutcomeStaysOpenIsNoAnswerAndAGoneSandboxAfterItIsNoAnswerToo(): void
    {
        for ($callIndex = 0; $callIndex < 40; $callIndex++) {
            $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        }
        try {
            $this->transport->execute($this->buildHandle(), 'make', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
        }

        $this->mockHandler->reset();
        $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->execute($this->buildHandle(), 'make', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode, 'it may have run in the sandbox that ended: never run again elsewhere');
            self::assertFalse($sandboxRunnerException->isSessionGone());
        }
    }

    public function testContinueIsRepeatedOverAnOutageAndTheRequestIsMarkedOnlyOnceTaken(): void
    {
        $this->queueJson(201, ['execId' => 'x_5', 'state' => 'running']);
        $driveRequest = ['requestId' => 'r1', 'verb' => 'commit', 'payload' => []];
        $this->queueEvents([['type' => 'request', 'seq' => 1, 'kind' => 'drive', 'requests' => [$driveRequest]]]);
        self::assertSame('DRIVE_REQUESTS', $this->transport->execute($this->buildHandle(), 'drive commit -m x', 'default', null, 60, false)['status']);

        $this->mockHandler->append(new ConnectException('refused', new Request('POST', '/')));
        $this->queueError(502, SandboxRunnerException::UPSTREAM_UNCLEAR);
        $this->queueJson(202, ['state' => 'running']);
        $this->queueEvents([['type' => 'resumed', 'seq' => 2], ['type' => 'exit', 'seq' => 3, 'result' => ['status' => 'OK', 'exitCode' => 0]]]);

        self::assertSame(0, $this->transport->continueExec($this->buildHandle(), 'x_5', [['requestId' => 'r1', 'ok' => true]], 60)['exitCode']);
        self::assertSame([250, 500], $this->transport->pausesMilliseconds);
        self::assertSame(['responses' => [['requestId' => 'r1', 'ok' => true]]], $this->jsonBodyAt(4), 'the same answers again');
        self::assertSame('after=1&waitSeconds=8', $this->requestAt(5)->getUri()->getQuery());
        self::assertSame(0, $this->transport->countKeptExecStates(), 'nothing kept after the exit');
    }

    public function testAContinueThatFailsForGoodMarksNothingAndKeepsNoState(): void
    {
        $this->queueJson(201, ['execId' => 'x_6', 'state' => 'running']);
        $driveRequest = ['requestId' => 'r2', 'verb' => 'pull', 'payload' => []];
        $this->queueEvents([['type' => 'request', 'seq' => 1, 'kind' => 'drive', 'requests' => [$driveRequest]]]);
        $this->transport->execute($this->buildHandle(), 'drive pull', 'default', null, 60, false);
        self::assertSame(1, $this->transport->countKeptExecStates(), 'the paused exec keeps its cursor');

        for ($callIndex = 0; $callIndex < 40; $callIndex++) {
            $this->mockHandler->append(new ConnectException('refused', new Request('POST', '/')));
        }
        try {
            $this->transport->continueExec($this->buildHandle(), 'x_6', [['requestId' => 'r2', 'ok' => true]], 60);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
        }
        self::assertSame(0, $this->transport->countKeptExecStates(), 'no cursor and no "answered" mark left behind');
    }

    public function testRateLimitedIsWaitedForByItsRetryAfterAndRepeated(): void
    {
        $this->queueError(429, SandboxRunnerException::RATE_LIMITED, ['Retry-After' => '2']);
        $this->queueError(429, SandboxRunnerException::RATE_LIMITED);
        $this->queueJson(200, ['files' => []]);

        self::assertSame(['files' => []], $this->transport->readManifest($this->buildHandle()));
        self::assertSame([2000, 1000], $this->transport->pausesMilliseconds);

        // past the limit the refusal is thrown
        for ($callIndex = 0; $callIndex < 3; $callIndex++) {
            $this->queueError(429, SandboxRunnerException::RATE_LIMITED, ['Retry-After' => '30']);
        }
        try {
            $this->transport->readManifest($this->buildHandle());
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::RATE_LIMITED, $sandboxRunnerException->runnerErrorCode);
        }
    }

    public function testAResultReadThatFailsAfterTheEndIsAskedAgainAndNeverRepeatsTheStart(): void
    {
        $this->queueJson(201, ['execId' => 'x_8', 'state' => 'running']);
        $this->queueEvents([['type' => 'end', 'reason' => 'exit', 'next' => 9]]);
        $this->mockHandler->append(new ConnectException('refused', new Request('GET', '/')));
        $this->queueJson(200, ['execId' => 'x_8', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 4]]);

        self::assertSame(4, $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false)['exitCode']);
        self::assertCount(1, array_filter($this->findRequestLines(), static fn(string $line): bool => $line === 'POST /v1/sandboxes/sbx_one/execs'));

        // the sandbox ends between the end event and the result read: NO_ANSWER, not "gone" (which would run it again)
        $this->queueJson(201, ['execId' => 'x_9', 'state' => 'running']);
        $this->queueEvents([['type' => 'end', 'reason' => 'exit', 'next' => 3]]);
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
            self::assertFalse($sandboxRunnerException->isSessionGone());
        }
    }

    public function testAFollowWithoutWaitPausesBetweenItsPolls(): void
    {
        $this->transport = new TestableSandboxServiceRunnerTransportService($this->mockHandler, TestableSandboxServiceRunnerTransportService::buildSettings(0));
        $this->queueJson(201, ['execId' => 'x_12', 'state' => 'running']);
        $this->queueEvents([['type' => 'end', 'reason' => 'waitElapsed', 'next' => 0]]);
        $this->queueEvents([['type' => 'end', 'reason' => 'waitElapsed', 'next' => 0]]);
        $this->queueEvents([['type' => 'exit', 'seq' => 1, 'result' => ['status' => 'OK', 'exitCode' => 0]]]);

        self::assertSame(0, $this->transport->execute($this->buildHandle(), 'job', 'default', null, 60, false)['exitCode']);
        self::assertSame([1000, 1000], $this->transport->pausesMilliseconds, 'no unbraked poll loop');
    }

    public function testTheOutputListenerGetsTheOutputOfACommandThatFinishedInTheStartAnswer(): void
    {
        $this->queueJson(201, ['execId' => 'x_13', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 0]]);
        $this->queueEvents([
            ['type' => 'stdout', 'seq' => 1, 'data' => "hello\n"],
            ['type' => 'exit', 'seq' => 2, 'result' => ['status' => 'OK', 'exitCode' => 0]],
        ]);
        $outputLines = [];

        $execAnswer = $this->transport->execute($this->buildHandle(), 'echo hello', 'default', null, 60, false, static function (string $stream, string $text) use (&$outputLines): void {
            $outputLines[] = $stream . ':' . $text;
        });

        self::assertSame(0, $execAnswer['exitCode']);
        self::assertSame(["stdout:hello\n"], $outputLines);
        self::assertSame('after=0&waitSeconds=8', $this->requestAt(1)->getUri()->getQuery());
    }

    public function testExecStateIsForgottenWhenTheFollowGivesUp(): void
    {
        $this->queueJson(201, ['execId' => 'x_14', 'state' => 'running']);
        $driveRequest = ['requestId' => 'r3', 'verb' => 'pull', 'payload' => []];
        $this->queueEvents([['type' => 'request', 'seq' => 1, 'kind' => 'drive', 'requests' => [$driveRequest]]]);
        $this->transport->execute($this->buildHandle(), 'drive pull', 'default', null, 60, false);
        $this->queueJson(202, ['state' => 'running']);
        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        try {
            $this->transport->continueExec($this->buildHandle(), 'x_14', [['requestId' => 'r3', 'ok' => true]], 60);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode);
        }
        self::assertSame(0, $this->transport->countKeptExecStates());
    }

    // ---------------------------------------------------------------------------------------------------------------
    // detaching: the window, reading and killing an exec (SandboxDetachableExecTransport)
    // ---------------------------------------------------------------------------------------------------------------

    public function testAWindowThatEndsLeavesTheCommandRunningWithoutNoAnswerOrKill(): void
    {
        $this->transport->secondsPerCall = 10.0;
        $this->queueJson(201, ['execId' => 'x_20', 'state' => 'running']);
        $this->queueEvents([['type' => 'stdout', 'seq' => 1, 'data' => "compiling 1\n"], ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 1]]);
        $this->queueEvents([['type' => 'stdout', 'seq' => 2, 'data' => "compiling 2\n"], ['type' => 'end', 'reason' => 'waitElapsed', 'next' => 2]]);
        $outputLines = [];

        $windowResult = $this->transport->executeWithinWindow($this->buildHandle(), 'npm run build', 'default', 'work/c1', 1800, 25, static function (string $stream, string $text) use (&$outputLines): void {
            $outputLines[] = $text;
        });

        self::assertTrue($windowResult->isStillRunning());
        self::assertFalse($windowResult->hasEnded);
        self::assertNull($windowResult->execAnswer);
        self::assertSame('x_20', $windowResult->execId);
        self::assertSame("compiling 1\ncompiling 2\n", $windowResult->outputSoFar);
        self::assertSame(["compiling 1\n", "compiling 2\n"], $outputLines, 'the caller\'s listener sees the lines too');
        self::assertSame(['POST /v1/sandboxes/sbx_one/execs', 'GET /v1/sandboxes/sbx_one/execs/x_20/events', 'GET /v1/sandboxes/sbx_one/execs/x_20/events'], $this->findRequestLines(), 'no kill, no result read, no further call');
        $startBody = $this->jsonBodyAt(0);
        self::assertSame(1800, $startBody['timeoutSeconds'], 'the runner\'s limit is the job limit');
        self::assertSame(8, $startBody['waitSeconds']);
        self::assertArrayNotHasKey('background', $startBody, 'a foreground exec');
        self::assertSame('after=0&waitSeconds=8', $this->requestAt(1)->getUri()->getQuery());
        self::assertSame('after=1&waitSeconds=5', $this->requestAt(2)->getUri()->getQuery(), 'the last events call waits only the rest of the window');
        self::assertSame(0, $this->transport->countKeptExecStates());
    }

    public function testACommandThatEndsWithinTheWindowAnswersItsResult(): void
    {
        $this->queueJson(201, ['execId' => 'x_21', 'state' => 'running']);
        $this->queueEvents([['type' => 'stdout', 'seq' => 1, 'data' => 'ok'], ['type' => 'exit', 'seq' => 2, 'result' => ['status' => 'OK', 'exitCode' => 0, 'cwd' => '/workspace/app']]]);

        $windowResult = $this->transport->executeWithinWindow($this->buildHandle(), 'make', 'default', null, 600, 30);

        self::assertTrue($windowResult->hasEnded);
        self::assertSame(0, $windowResult->execAnswer['exitCode']);
        self::assertSame('/workspace/app', $windowResult->execAnswer['cwd']);
        self::assertSame('ok', $windowResult->outputSoFar);
        self::assertGreaterThan(0.0, $windowResult->secondsLeftInWindow);
    }

    public function testAWindowOfFiveSecondsStartsWithAWaitOfFive(): void
    {
        $this->queueJson(201, ['execId' => 'x_22', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 0]]);

        $windowResult = $this->transport->executeWithinWindow($this->buildHandle(), 'true', 'default', null, 600, 5);

        self::assertTrue($windowResult->hasEnded);
        self::assertSame(5, $this->jsonBodyAt(0)['waitSeconds']);
    }

    public function testAPauseWithinTheWindowIsHandedBackAndTheContinueFollowsOnFromTheCursor(): void
    {
        $driveRequest = ['requestId' => 'r1', 'verb' => 'commit', 'payload' => []];
        $this->queueJson(201, ['execId' => 'x_23', 'state' => 'running']);
        $this->queueEvents([['type' => 'stdout', 'seq' => 1, 'data' => 'saving'], ['type' => 'request', 'seq' => 2, 'kind' => 'drive', 'requests' => [$driveRequest]]]);

        $pausedResult = $this->transport->executeWithinWindow($this->buildHandle(), 'drive commit -m x && sleep 100', 'default', null, 600, 30);

        self::assertTrue($pausedResult->isPaused());
        self::assertSame([$driveRequest], $pausedResult->execAnswer['driveRequests']);
        self::assertSame(1, $this->transport->countKeptExecStates(), 'the cursor of a paused exec is kept');

        $this->queueJson(202, ['state' => 'running']);
        $this->queueEvents([['type' => 'resumed', 'seq' => 3], ['type' => 'exit', 'seq' => 4, 'result' => ['status' => 'OK', 'exitCode' => 0]]]);
        $endedResult = $this->transport->continueExecWithinWindow($this->buildHandle(), 'x_23', [['requestId' => 'r1', 'ok' => true]], 600, 20);

        self::assertTrue($endedResult->hasEnded);
        self::assertSame('after=2&waitSeconds=8', $this->requestAt(3)->getUri()->getQuery());
        self::assertSame(0, $this->transport->countKeptExecStates());
    }

    public function testAContinueWithoutWindowAnswersAndDoesNotFollow(): void
    {
        $this->queueJson(202, ['state' => 'running']);

        $windowResult = $this->transport->continueExecWithinWindow($this->buildHandle(), 'x_24', [['requestId' => 'r2', 'ok' => false, 'message' => 'refused']], 0, 0);

        self::assertTrue($windowResult->isStillRunning());
        self::assertSame(['POST /v1/sandboxes/sbx_one/execs/x_24/continue'], $this->findRequestLines());
        self::assertSame(['responses' => [['requestId' => 'r2', 'ok' => false, 'message' => 'refused']]], $this->jsonBodyAt(0));
        self::assertSame(0, $this->transport->countKeptExecStates());
    }

    public function testReadExecShowsPausedAsPausedAndAFinishedExecWithItsResult(): void
    {
        $driveRequest = ['requestId' => 'r3', 'verb' => 'commit', 'payload' => []];
        $this->queueJson(200, ['execId' => 'x_25', 'state' => 'paused', 'shell' => 'default', 'startedAt' => '2026-12-04T10:00:00Z', 'requests' => [$driveRequest]]);
        $pausedView = $this->transport->readExec($this->buildHandle(), 'x_25');

        self::assertTrue($pausedView->isPaused(), 'not turned into running as the job view does');
        self::assertSame(1, $pausedView->driveRequests->count());
        self::assertSame('r3', $pausedView->driveRequests->first()->requestId);
        self::assertSame('commit', $pausedView->driveRequests->first()->verb);
        self::assertSame([], $pausedView->driveRequests->first()->payload);
        self::assertSame('default', $pausedView->shellName);
        self::assertSame(strtotime('2026-12-04T10:00:00Z'), $pausedView->startedAt);

        $this->queueJson(200, ['execId' => 'x_25', 'state' => 'finished', 'result' => ['status' => 'OK', 'exitCode' => 3, 'durationMs' => 41000]]);
        $finishedView = $this->transport->readExec($this->buildHandle(), 'x_25');

        self::assertTrue($finishedView->isFinished());
        self::assertSame(3, $finishedView->findExitCode());
        self::assertSame('OK', $finishedView->findResultStatus());

        $this->queueError(404, SandboxRunnerException::EXEC_NOT_FOUND);
        try {
            $this->transport->readExec($this->buildHandle(), 'x_404');
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::EXEC_NOT_FOUND, $sandboxRunnerException->runnerErrorCode);
        }
    }

    public function testKillExecPostsKillAndAMissingExecIsNoError(): void
    {
        $this->queueJson(200, ['execId' => 'x_26', 'state' => 'finished', 'result' => ['status' => 'KILLED']]);
        $this->transport->killExec($this->buildHandle(), 'x_26');
        self::assertSame(self::SANDBOX_URL . '/execs/x_26/kill', (string)$this->requestAt(0)->getUri());
        self::assertSame(['signal' => 'KILL'], $this->jsonBodyAt(0));

        $this->queueError(404, SandboxRunnerException::EXEC_NOT_FOUND);
        $this->transport->killExec($this->buildHandle(), 'x_27');

        $this->queueError(410, SandboxRunnerException::SANDBOX_GONE);
        $this->expectException(SandboxRunnerException::class);
        $this->transport->killExec($this->buildHandle(), 'x_28');
    }

    // ---------------------------------------------------------------------------------------------------------------
    // helpers
    // ---------------------------------------------------------------------------------------------------------------

    protected function buildHandle(): SandboxRunnerHandle
    {
        return SandboxRunnerHandle::forServiceSandbox(self::SANDBOX_URL, 'sbx_one', 'tok_1', strtotime('2030-01-01T00:00:00Z'));
    }

    /**
     * @return array<string, mixed>
     */
    protected function buildCreateAnswer(string $sandboxId = 'sbx_one'): array
    {
        return [
            'sandboxId' => $sandboxId,
            'created' => true,
            'state' => 'ready',
            'url' => FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/' . $sandboxId,
            'token' => 'tok_1',
            'tokenExpiresAt' => '2030-01-01T00:00:00Z',
            'pool' => 'default',
            'restoreState' => 'none',
        ];
    }

    /**
     * @return string[] `METHOD path` of every request, in order
     */
    protected function findRequestLines(): array
    {
        return array_map(static fn(array $entry): string => $entry['request']->getMethod() . ' ' . $entry['request']->getUri()->getPath(), $this->transport->history);
    }

    /**
     * @param array<string, mixed> $data
     */
    protected function queueJson(int $status, array $data): void
    {
        $this->mockHandler->append(new Response($status, ['Content-Type' => 'application/json'], (string)json_encode($data)));
    }

    /**
     * @param array<string, string> $headers
     */
    protected function queueError(int $status, string $code, array $headers = []): void
    {
        $this->mockHandler->append(new Response($status, ['Content-Type' => 'application/json'] + $headers, (string)json_encode(['error' => $code, 'message' => 'test', 'requestId' => 'req-1'])));
    }

    /**
     * @param array<int, array<string, mixed>> $events
     */
    protected function queueEvents(array $events): void
    {
        $this->queueRawEvents(implode("\n", array_map(static fn(array $event): string => (string)json_encode($event), $events)) . "\n");
    }

    protected function queueRawEvents(string $ndjson): void
    {
        $this->mockHandler->append(new Response(200, ['Content-Type' => 'application/x-ndjson'], $ndjson));
    }

    /**
     * A body that gives `$text`, then fails like a reset connection.
     */
    protected function buildBrokenStream(string $text): PumpStream
    {
        $isDelivered = false;
        return new PumpStream(static function () use (&$isDelivered, $text): string {
            if (!$isDelivered) {
                $isDelivered = true;
                return $text;
            }
            throw new RuntimeException('connection reset by peer');
        });
    }

    protected function requestAt(int $index): RequestInterface
    {
        return $this->transport->history[$index]['request'];
    }

    /**
     * @return array<string, mixed>
     */
    protected function jsonBodyAt(int $index): array
    {
        return (array)json_decode((string)$this->requestAt($index)->getBody(), true);
    }
}
