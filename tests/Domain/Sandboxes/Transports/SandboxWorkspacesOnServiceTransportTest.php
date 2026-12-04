<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxDirectRunnerTransportService;
use DDD\Infrastructure\Exceptions\ConflictException;
use DDD\Tests\AgentSandbox\Fakes\Service\FakeSandboxServiceHandler;
use DDD\Tests\AgentSandbox\Fakes\Service\ServiceTransportSandboxWorkspacesService;
use DDD\Tests\AgentSandbox\Fakes\Service\SmallInlineServiceTransportSandboxWorkspacesService;
use GuzzleHttp\Client;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Psr7\Response;
use PHPUnit\Framework\TestCase;

/**
 * The workspace service over the `service` transport (real client and transport, the sandbox service in memory behind a
 * Guzzle handler): claim = create + restore, the session handle in the cache, release, a lost sandbox, no capacity,
 * the idle release, token refresh, an unreachable service, and the switch between the transports.
 */
class SandboxWorkspacesOnServiceTransportTest extends TestCase
{
    public function testAClaimCreatesAndRestoresAndTheHandleIsKeptInTheCache(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n", 'lib/tool.py' => "print(1)\n"]);

        $sandboxFileWrite = $sandboxWorkspacesService->writeWorkspaceFileBytes('space-7', 'out/report.csv', "a;b\n1;2\n", 'conversation-1');

        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-7');
        self::assertSame("# notes\n", $fakeService->sandboxesById[$sandboxId]['files']['NOTES.md'], 'the restore brought the stored files');
        self::assertSame("a;b\n1;2\n", $fakeService->sandboxesById[$sandboxId]['files']['out/report.csv']);
        self::assertSame('/workspace/.preload', $fakeService->sandboxesById[$sandboxId]['env']['SANDBOX_PRELOAD'], 'the environment goes with the create');
        self::assertSame(SandboxWorkspaceSyncResult::CHANGE_NEW, $sandboxFileWrite->syncResult->changes[0]->change);
        self::assertSame(['POST /v1/sandboxes', 'POST /v1/sandboxes/' . $sandboxId . '/restore'], array_slice($fakeService->findRequestLines(), 0, 2));

        $sandboxSession = $sandboxWorkspacesService->findSession('space-7');
        $sandboxRunnerHandle = $sandboxSession->getRunnerHandle();
        self::assertSame(SandboxRunnerHandle::TRANSPORT_SERVICE, $sandboxRunnerHandle->transport);
        self::assertSame($sandboxId, $sandboxSession->sessionId);
        self::assertSame(FakeSandboxServiceHandler::BASE_URL . '/v1/sandboxes/' . $sandboxId, $sandboxRunnerHandle->url);
        self::assertContains($sandboxRunnerHandle->token, $fakeService->sandboxesById[$sandboxId]['tokens']);
        self::assertGreaterThan(time(), (int)$sandboxRunnerHandle->tokenExpiresAt);

        foreach ($fakeService->requests as $request) {
            self::assertSame('gw-test', $request['headers']['x-gateway-token'] ?? null, 'the gateway header goes with every call');
            $isControl = in_array($request['path'], ['/v1/sandboxes', '/v1/sandboxes/' . $sandboxId], true);
            self::assertSame($isControl, isset($request['headers']['x-api-key']), 'the API key only on the control plane: ' . $request['path']);
            self::assertSame(!$isControl, isset($request['headers']['authorization']), 'the token only on the data plane: ' . $request['path']);
        }

        $sandboxWorkspacesService->flushPendingChanges('space-7');
        self::assertTrue($sandboxWorkspacesService->getSavedManifestFromStore('space-7')->files->hasPath('out/report.csv'));
    }

    public function testAReleaseSavesFirstAndTheNextCallCreatesAndRestoresAgain(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-8', 'out/a.txt', 'one', 'conversation-1');
        $firstSandboxId = (string)$fakeService->findSandboxIdOfKey('space-8');

        self::assertTrue($sandboxWorkspacesService->releaseSession('space-8'));

        self::assertContains('DELETE /v1/sandboxes/' . $firstSandboxId, $fakeService->findRequestLines());
        self::assertSame([], $fakeService->sandboxesById);
        self::assertSame('one', $sandboxWorkspacesService->readWorkspaceFileBytes('space-8', 'out/a.txt'));
        self::assertSame(2, $fakeService->createCount);
    }

    public function testAGoneSandboxIsCreatedAndRestoredAgainAndTheCallSaysSo(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-9', ['NOTES.md' => 'kept']);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-9', 'NOTES.md');
        $fakeService->dropSandbox((string)$fakeService->findSandboxIdOfKey('space-9'));
        $sandboxWorkspacesService->startCallTimings();

        self::assertSame('kept', $sandboxWorkspacesService->readWorkspaceFileBytes('space-9', 'NOTES.md'));

        self::assertTrue($sandboxWorkspacesService->lastCallRestartedSession);
        self::assertSame(2, $fakeService->createCount);
    }

    public function testASandboxNotFoundCountsAsGoneAndALiveSandboxOfTheKeyIsAttachedNotReleased(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-9', ['NOTES.md' => 'kept']);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-9', 'NOTES.md');
        $liveSandboxId = (string)$fakeService->findSandboxIdOfKey('space-9');
        $fakeService->failNext('files.get', 404, 'SANDBOX_NOT_FOUND');
        $sandboxWorkspacesService->startCallTimings();

        self::assertSame('kept', $sandboxWorkspacesService->readWorkspaceFileBytes('space-9', 'NOTES.md'));
        self::assertTrue($sandboxWorkspacesService->lastCallRestartedSession);
        // the service still holds the sandbox of the key (created: false): attached, never released, not restored again
        self::assertNotContains('DELETE /v1/sandboxes/' . $liveSandboxId, $fakeService->findRequestLines());
        self::assertSame($liveSandboxId, $fakeService->findSandboxIdOfKey('space-9'));
        self::assertSame($liveSandboxId, $sandboxWorkspacesService->findSession('space-9')->sessionId);
        self::assertCount(1, array_filter($fakeService->findRequestLines(), static fn(string $line): bool => str_ends_with($line, '/restore')));
    }

    public function testTwoConversationsOfOneAgentSpaceShareOneSandboxAndBothWork(): void
    {
        $firstProcess = new ServiceTransportSandboxWorkspacesService();
        $secondProcess = ServiceTransportSandboxWorkspacesService::besideOf($firstProcess);
        $fakeService = $firstProcess->fakeSandboxServiceHandler;
        $firstProcess->createWorkspaceFromFiles('space-12', ['NOTES.md' => "# notes\n"]);

        // conversation 1 claims the sandbox; conversation 2 runs in another process that never saw the session
        $firstProcess->writeWorkspaceFileBytes('space-12', 'out/one.txt', 'one', 'conversation-1');
        $secondProcess->writeWorkspaceFileBytes('space-12', 'out/two.txt', 'two', 'conversation-2');
        // both go on in the same sandbox
        $firstProcess->writeWorkspaceFileBytes('space-12', 'out/three.txt', 'three', 'conversation-1');

        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-12');
        self::assertCount(1, $fakeService->sandboxesById, 'one sandbox for the agent space');
        self::assertSame(1, $fakeService->createCount, 'one sandbox created');
        self::assertCount(2, array_filter($fakeService->findRequestLines(), static fn(string $line): bool => $line === 'POST /v1/sandboxes'), 'the second create answered created: false');
        self::assertSame($sandboxId, $secondProcess->findSession('space-12')->sessionId);
        self::assertSame(['one', 'two', 'three'], [
            $fakeService->sandboxesById[$sandboxId]['files']['out/one.txt'],
            $fakeService->sandboxesById[$sandboxId]['files']['out/two.txt'],
            $fakeService->sandboxesById[$sandboxId]['files']['out/three.txt'],
        ]);
        self::assertSame('two', $firstProcess->readWorkspaceFileBytes('space-12', 'out/two.txt'), 'conversation 1 sees what conversation 2 wrote');
        self::assertSame("# notes\n", $secondProcess->readWorkspaceFileBytes('space-12', 'NOTES.md'));
        $requestLines = $fakeService->findRequestLines();
        self::assertSame([], array_values(array_filter($requestLines, static fn(string $line): bool => str_starts_with($line, 'DELETE '))), 'nothing released');
        self::assertCount(1, array_filter($requestLines, static fn(string $line): bool => str_ends_with($line, '/restore')), 'restored once');
    }

    public function testARestoreAnsweredAlreadyRestoredAttachesToTheSandbox(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $fakeService->failNext('restore', 409, 'ALREADY_RESTORED');

        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-13', 'out/a.txt', 'a', 'conversation-1');

        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-13');
        self::assertSame('a', $fakeService->sandboxesById[$sandboxId]['files']['out/a.txt']);
        self::assertSame($sandboxId, $sandboxWorkspacesService->findSession('space-13')->sessionId);
        self::assertNotContains('DELETE /v1/sandboxes/' . $sandboxId, $fakeService->findRequestLines());
    }

    public function testNoCapacityReleasesOwnIdleSandboxesOnceThenRefusesClearly(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-1', 'missing.txt');
        $this->expectException(ConflictException::class);
        $this->expectExceptionMessage('Every sandbox slot is in use');
        try {
            $sandboxWorkspacesService->readWorkspaceFileBytes('space-2', 'missing.txt');
        } finally {
            $createLines = array_filter($sandboxWorkspacesService->fakeSandboxServiceHandler->findRequestLines(), static fn(string $line): bool => $line === 'POST /v1/sandboxes');
            self::assertCount(3, $createLines, 'space-1, then space-2 twice (before and after the idle release)');
        }
    }

    public function testTheTenantQuotaIsTreatedLikeNoCapacity(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->fakeSandboxServiceHandler->failNext('create', 429, 'TENANT_QUOTA_EXCEEDED');
        self::assertNull($sandboxWorkspacesService->readWorkspaceFileBytes('space-1', 'missing.txt'), 'the second create (after the idle release) found room');
        self::assertSame(1, $sandboxWorkspacesService->fakeSandboxServiceHandler->createCount);
    }

    public function testAnIdleOwnSandboxIsReleasedForACreateOfAnotherWorkspace(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-1', 'out/x.txt', 'x', 'conversation-1');
        $cachedSession = $sandboxWorkspacesService->findSession('space-1');
        $cachedSession->lastUsedAt = time() - 3600;
        $sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.session.space-1', $cachedSession->toArray());

        self::assertNull($sandboxWorkspacesService->readWorkspaceFileBytes('space-2', 'missing.txt'));

        self::assertNull($sandboxWorkspacesService->findSession('space-1'));
        self::assertNotNull($fakeService->findSandboxIdOfKey('space-2'));
        self::assertTrue($sandboxWorkspacesService->getSavedManifestFromStore('space-1')->files->hasPath('out/x.txt'), 'saved before it was released');
    }

    public function testAnExpiredTokenIsRefreshedAndTheCallGoesOnInTheSameSandbox(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-5', ['NOTES.md' => 'kept']);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-5', 'NOTES.md');
        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-5');
        $fakeService->expireTokens();
        $sandboxWorkspacesService->startCallTimings();

        self::assertSame('kept', $sandboxWorkspacesService->readWorkspaceFileBytes('space-5', 'NOTES.md'));

        self::assertFalse($sandboxWorkspacesService->lastCallRestartedSession);
        self::assertSame(1, $fakeService->createCount);
        self::assertContains('POST /v1/sandboxes/' . $sandboxId . '/token', $fakeService->findRequestLines());
    }

    public function testATokenThatExpiresSoonIsRefreshedBeforeTheCall(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-6', 'a.txt', 'a', 'conversation-1');
        $cachedSession = $sandboxWorkspacesService->findSession('space-6');
        $cachedSession->getRunnerHandle()->tokenExpiresAt = time() + 5;
        $sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.session.space-6', $cachedSession->toArray());
        $requestCountBefore = count($fakeService->requests);

        self::assertSame('a', $sandboxWorkspacesService->readWorkspaceFileBytes('space-6', 'a.txt'));

        $linesOfCall = array_slice($fakeService->findRequestLines(), $requestCountBefore);
        self::assertStringEndsWith('/token', $linesOfCall[0], 'refreshed first, no refused call');
        self::assertStringContainsString('/files/a.txt', $linesOfCall[1]);
    }

    public function testAnUnreachableServiceIsAskedOnceMore(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-4', ['NOTES.md' => 'kept']);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-4', 'NOTES.md');
        $fakeService->failNext('files.get', 0, 'UNREACHABLE');
        $sandboxWorkspacesService->startCallTimings();

        self::assertSame('kept', $sandboxWorkspacesService->readWorkspaceFileBytes('space-4', 'NOTES.md'));

        self::assertFalse($sandboxWorkspacesService->lastCallRestartedSession);
        self::assertSame(1, $fakeService->createCount);
    }

    public function testTheFirstConnectionToAFreshPodIsRetriedDuringTheRestore(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $fakeService->failNext('restore', 503, 'UNAVAILABLE');
        $fakeService->failNext('restore', 0, 'UNREACHABLE');

        self::assertNull($sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'missing.txt'));

        self::assertSame([250, 500], $sandboxWorkspacesService->testableSandboxServiceRunnerTransportService->pausesMilliseconds);
        self::assertSame(1, $fakeService->createCount);
    }

    public function testAFailedUploadOfALargeFileAfterTheRestoreReleasesTheOwnSandbox(): void
    {
        $sandboxWorkspacesService = new SmallInlineServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-20', ['NOTES.md' => 'small', 'data/big.bin' => str_repeat('x', 100)]);
        $fakeService->failNext('files.put', 413, 'QUOTA_EXCEEDED');

        try {
            $sandboxWorkspacesService->readWorkspaceFileBytes('space-20', 'NOTES.md');
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame('QUOTA_EXCEEDED', $sandboxRunnerException->runnerErrorCode);
        }
        self::assertContains('DELETE /v1/sandboxes/' . 'sbx_' . str_pad('1', 26, 'a', STR_PAD_LEFT), $fakeService->findRequestLines(), 'the half-restored own sandbox went back');
        self::assertNull($fakeService->findSandboxIdOfKey('space-20'));
        self::assertNull($sandboxWorkspacesService->findSession('space-20'));

        // the next call restores it whole
        self::assertSame(str_repeat('x', 100), $sandboxWorkspacesService->readWorkspaceFileBytes('space-20', 'data/big.bin'));
    }

    public function testANeverRestoredSandboxOfTheKeyIsRestoredAndGetsItsLargeFiles(): void
    {
        // a process ended between create and restore: the service still holds the empty sandbox of the key
        $sandboxWorkspacesService = new SmallInlineServiceTransportSandboxWorkspacesService();
        $fakeService = $sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-21', ['NOTES.md' => 'small', 'data/big.bin' => str_repeat('y', 100)]);
        $orphanSandboxId = $fakeService->addUnrestoredSandbox('space-21');

        self::assertSame(str_repeat('y', 100), $sandboxWorkspacesService->readWorkspaceFileBytes('space-21', 'data/big.bin'));

        self::assertSame(1, $fakeService->createCount, 'no second sandbox: the orphan is used');
        self::assertContains('POST /v1/sandboxes/' . $orphanSandboxId . '/restore', $fakeService->findRequestLines());
        self::assertSame('small', $fakeService->sandboxesById[$orphanSandboxId]['files']['NOTES.md']);
        self::assertSame('done', $fakeService->sandboxesById[$orphanSandboxId]['restoreState']);
    }

    public function testATokenRefreshKeepsTheTokenOfAnotherProcessValid(): void
    {
        $firstProcess = new ServiceTransportSandboxWorkspacesService();
        $secondProcess = ServiceTransportSandboxWorkspacesService::besideOf($firstProcess);
        $fakeService = $firstProcess->fakeSandboxServiceHandler;
        $firstProcess->writeWorkspaceFileBytes('space-22', 'a.txt', 'a', 'conversation-1');
        self::assertSame('a', $secondProcess->readWorkspaceFileBytes('space-22', 'a.txt'));
        $secondHandle = $secondProcess->findSession('space-22')->getRunnerHandle();

        $firstProcess->testableSandboxServiceRunnerTransportService->refreshToken($firstProcess->findSession('space-22')->getRunnerHandle());
        $requestCountBefore = count($fakeService->requests);

        self::assertSame('a', $secondProcess->readWorkspaceFileBytes('space-22', 'a.txt'));
        $linesOfCall = array_slice($fakeService->findRequestLines(), $requestCountBefore);
        self::assertCount(1, $linesOfCall, 'the older token still works: no refusal, no refresh');
        self::assertSame('Bearer ' . $secondHandle->token, $fakeService->requests[$requestCountBefore]['headers']['authorization']);
    }

    public function testASessionKeepsItsTransportWhenTheSettingChanges(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxRunnerClientService = $sandboxWorkspacesService->serviceSandboxRunnerClientService;
        $directHistory = [];
        $directMock = new MockHandler([
            new Response(201, [], (string)json_encode(['sessionId' => 's_direct', 'uid' => 20001, 'workspace' => '/workspace', 'restoredFiles' => 0])),
            new Response(200, [], 'from the pod'),
        ]);
        $directHandlerStack = HandlerStack::create($directMock);
        $directHandlerStack->push(Middleware::history($directHistory));
        $sandboxDirectRunnerTransportService = new SandboxDirectRunnerTransportService();
        $sandboxDirectRunnerTransportService->setClientForAddress('10.0.0.9:8080', new Client(['handler' => $directHandlerStack, 'base_uri' => 'http://10.0.0.9:8080']));
        $sandboxRunnerClientService->useTransport($sandboxDirectRunnerTransportService);
        $sandboxRunnerClientService->transportNameForTest = SandboxRunnerHandle::TRANSPORT_DIRECT;

        // a session claimed over `direct` before the switch (the real client would resolve the configured host)
        $directSession = $this->claimDirectSessionThroughTheClient($sandboxWorkspacesService, 'space-2', '10.0.0.9:8080');
        self::assertSame(SandboxRunnerHandle::TRANSPORT_DIRECT, $directSession->getTransportName());

        $sandboxRunnerClientService->transportNameForTest = SandboxRunnerHandle::TRANSPORT_SERVICE;
        self::assertSame('from the pod', $sandboxWorkspacesService->readWorkspaceFileBytes('space-2', 'a.txt'), 'the live direct session is still served by its pod');
        self::assertSame('/v1/sessions/s_direct/files/a.txt', $directHistory[1]['request']->getUri()->getPath());
        self::assertSame([], $sandboxWorkspacesService->fakeSandboxServiceHandler->requests, 'the service saw nothing');

        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'b.txt', 'b', 'conversation-1');
        self::assertSame(SandboxRunnerHandle::TRANSPORT_SERVICE, $sandboxWorkspacesService->findSession('space-3')->getTransportName(), 'a new session goes over the service');
    }

    /**
     * Claims over `direct` on one literal pod address and stores the session as the workspace service does.
     */
    protected function claimDirectSessionThroughTheClient(ServiceTransportSandboxWorkspacesService $sandboxWorkspacesService, string $workspaceKey, string $runnerAddress): SandboxSession
    {
        $claimAnswer = $sandboxWorkspacesService->serviceSandboxRunnerClientService->claimSession($runnerAddress, $workspaceKey, [], []);
        $sandboxSession = new SandboxSession();
        $sandboxSession->workspaceKey = $workspaceKey;
        $sandboxSession->setRunnerHandle(SandboxRunnerHandle::forDirectSession($runnerAddress, (string)$claimAnswer['sessionId']));
        $sandboxSession->claimedAt = time();
        $sandboxSession->lastUsedAt = time();
        $sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.session.' . $workspaceKey, $sandboxSession->toArray());
        return $sandboxWorkspacesService->findSession($workspaceKey);
    }
}
