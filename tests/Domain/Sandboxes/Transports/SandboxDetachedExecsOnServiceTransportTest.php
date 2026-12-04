<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Transports;

use DDD\Domain\AI\Exceptions\Conversations\AgentToolCallRefusedTemporarilyException;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDetachedExec;
use DDD\Domain\AI\Entities\Sandboxes\SandboxExecWindowResult;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Tests\AgentSandbox\Fakes\Service\ServiceTransportSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * Commands that run on after their window, over the `service` transport (real client and transport, the sandbox
 * service in memory): the mark beside the session, the read without a claim, the idle rule, the refused drive verb,
 * the kill and the save after the end.
 */
class SandboxDetachedExecsOnServiceTransportTest extends TestCase
{
    protected ServiceTransportSandboxWorkspacesService $sandboxWorkspacesService;

    protected function setUp(): void
    {
        $this->sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        // every call of the transport takes 10 s on its clock: a window of 30 s ends after a few events calls
        $this->sandboxWorkspacesService->testableSandboxServiceRunnerTransportService->secondsPerCall = 10.0;
        $this->sandboxWorkspacesService->createWorkspaceFromFiles('space-3', ['NOTES.md' => "# notes\n"]);
    }

    public function testACommandStillRunningAfterItsWindowIsMarkedBesideTheSessionAndNotSaved(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;

        $sandboxCommandRun = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40 && echo done', 600, 30);

        $sandboxDetachedExec = $sandboxCommandRun->detachedExec;
        self::assertNotNull($sandboxDetachedExec);
        self::assertTrue($sandboxCommandRun->isDetached());
        self::assertSame(SandboxExecWindowResult::STATUS_STILL_RUNNING, $sandboxCommandRun->execAnswer['status']);
        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-3');
        self::assertSame($sandboxId, $sandboxDetachedExec->sandboxId);
        self::assertContains($sandboxDetachedExec->shellName, ['default', 'shell2', 'shell3'], 'the conversation\'s own shell');
        self::assertSame('conversation-1', $sandboxDetachedExec->conversationKey);
        self::assertSame($sandboxId . ':' . $sandboxDetachedExec->execId, $sandboxDetachedExec->buildReference());
        self::assertSame(600 + 60, $sandboxDetachedExec->deadlineAt - $sandboxDetachedExec->startedAt, 'start + limit + a minute');
        self::assertNull($sandboxCommandRun->syncResult, 'nothing is saved while the command runs');
        self::assertSame('running', $fakeService->longExecsById[$sandboxDetachedExec->execId]['state'], 'not killed at the window end');
        self::assertSame([], $fakeService->killedExecIds);

        $sandboxDetachedExecs = $this->sandboxWorkspacesService->findDetachedExecs('space-3');
        self::assertSame(1, $sandboxDetachedExecs->count());
        self::assertSame(1, $this->sandboxWorkspacesService->countDetachedExecsOfConversation('space-3', 'conversation-1'));
        self::assertSame(0, $this->sandboxWorkspacesService->countDetachedExecsOfConversation('space-3', 'conversation-2'));
    }

    public function testTheNextCommandOfTheConversationRunsInAnotherShellAndNamesTheBusyOne(): void
    {
        $busyShellName = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec->shellName;

        $sandboxCommandRun = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'ls', 600, 30);

        self::assertNull($sandboxCommandRun->detachedExec);
        self::assertSame(0, $sandboxCommandRun->execAnswer['exitCode']);
        self::assertNotSame($busyShellName, $sandboxCommandRun->shellName);
        self::assertSame([$busyShellName], $sandboxCommandRun->busyShellNames);
        self::assertSame($busyShellName, $this->sandboxWorkspacesService->findDetachedExecsOfConversation('space-3', 'conversation-1')->findByShellName($busyShellName)->shellName);
    }

    /**
     * Every shell of the workspace busy with a command that runs on: the next command runs nothing and is refused for
     * now (a shell frees up when its command ends), never as an error of its input.
     */
    public function testACommandWhileEveryShellIsBusyIsRefusedForNow(): void
    {
        foreach (['conversation-1', 'conversation-2', 'conversation-3'] as $conversationKey) {
            self::assertNotNull($this->sandboxWorkspacesService->runShellCommandDetachable('space-3', $conversationKey, 'sleep 40', 600, 30)->detachedExec);
        }
        $executedCommandCount = count($this->sandboxWorkspacesService->fakeSandboxServiceHandler->executedCommands);

        try {
            $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-4', 'ls', 600, 30);
            self::fail('no refusal');
        } catch (AgentToolCallRefusedTemporarilyException $agentToolCallRefusedTemporarilyException) {
            self::assertStringStartsWith('Every shell of this workspace is busy', $agentToolCallRefusedTemporarilyException->getMessage());
            self::assertStringContainsString('Nothing was run', $agentToolCallRefusedTemporarilyException->getMessage());
            self::assertStringNotContainsString('again in', $agentToolCallRefusedTemporarilyException->getMessage(), 'no waiting time of its own: the plan note says when to run it again');
        }
        self::assertNotContains('ls', array_slice($this->sandboxWorkspacesService->fakeSandboxServiceHandler->executedCommands, $executedCommandCount), 'the command did not run (only the scratch folder of the conversation was made)');
    }

    public function testACommandThatEndsWithinItsWindowIsAnsweredAndSavedAsToday(): void
    {
        $sandboxCommandRun = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'echo hi > out/a.txt', 600, 30);

        self::assertNull($sandboxCommandRun->detachedExec);
        self::assertSame(0, $sandboxCommandRun->execAnswer['exitCode']);
        self::assertNotNull($sandboxCommandRun->syncResult);
        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-3')->count());
    }

    public function testReadingADetachedCommandNeverClaimsOrRestores(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxDetachedExec = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec;
        $sandboxId = $sandboxDetachedExec->sandboxId;
        $execId = $sandboxDetachedExec->execId;
        $createCount = $fakeService->createCount;

        $runningView = $this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxId, $execId);
        self::assertTrue($runningView->isRunning());

        $fakeService->finishExec($execId, ['status' => 'OK', 'exitCode' => 2, 'durationMs' => 41000]);
        $finishedView = $this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxId, $execId);
        self::assertTrue($finishedView->isFinished());
        self::assertSame(2, $finishedView->findExitCode());

        self::assertNull($this->sandboxWorkspacesService->readDetachedExec('space-3', 'sbx_other', $execId), 'another session than the cached one');
        self::assertNull($this->sandboxWorkspacesService->readDetachedExec('space-4', $sandboxId, $execId), 'no session of the workspace');
        self::assertNull($this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxId, 'x_404'), 'an exec the sandbox does not know');

        $fakeService->dropSandbox($sandboxId);
        self::assertNull($this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxId, $execId), 'the sandbox is gone (410)');
        self::assertSame($createCount, $fakeService->createCount, 'no read created or restored a sandbox');
    }

    public function testASessionWithADetachedCommandIsNotIdleUntilTheMarkIsGone(): void
    {
        $sandboxDetachedExec = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec;
        $this->markSessionUnusedForAnHour('space-3');

        self::assertSame([], $this->sandboxWorkspacesService->releaseIdleSessions());
        self::assertNotNull($this->sandboxWorkspacesService->findSession('space-3'));

        $this->sandboxWorkspacesService->forgetDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId);
        self::assertSame(['space-3'], $this->sandboxWorkspacesService->releaseIdleSessions());
    }

    public function testAMarkPastItsDeadlineNoLongerHoldsTheSession(): void
    {
        $sandboxSession = $this->sandboxWorkspacesService->findSession('space-3') ?? $this->claimSession('space-3');
        $this->sandboxWorkspacesService->rememberDetachedExec('space-3', SandboxDetachedExec::create('x_9', $sandboxSession->sessionId, 'default', 'conversation-1', time() - 4000, time() - 10));
        $this->markSessionUnusedForAnHour('space-3');

        self::assertSame(['space-3'], $this->sandboxWorkspacesService->releaseIdleSessions());
    }

    public function testAMarkOfAnotherSessionIsNotRead(): void
    {
        $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30);
        $this->sandboxWorkspacesService->releaseSession('space-3');

        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-3')->count(), 'the marks went with the session');
    }

    public function testADriveVerbOfADetachedCommandIsRefusedAndTheCommandGoesOn(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxDetachedExec = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec;
        $driveRequest = ['requestId' => 'r1', 'verb' => 'commit', 'payload' => ['message' => 'x']];
        $fakeService->pauseExec($sandboxDetachedExec->execId, [$driveRequest]);

        $pausedView = $this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId);
        self::assertTrue($pausedView->isPaused());
        self::assertSame(['r1'], $pausedView->driveRequests->getRequestIds());
        self::assertSame('commit', $pausedView->driveRequests->first()->verb);
        self::assertSame(['message' => 'x'], $pausedView->driveRequests->first()->payload);

        $this->sandboxWorkspacesService->refuseDriveRequestsOfDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId, $pausedView->driveRequests, 'Not available.');

        self::assertSame([['execId' => $sandboxDetachedExec->execId, 'responses' => [['requestId' => 'r1', 'ok' => false, 'message' => 'Not available.']]]], $fakeService->continues);
        self::assertTrue($this->sandboxWorkspacesService->readDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId)->isRunning());
    }

    public function testAKillEndsTheCommandAndDropsItsMark(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxDetachedExec = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec;

        $this->sandboxWorkspacesService->killDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId);

        self::assertSame([$sandboxDetachedExec->execId], $fakeService->killedExecIds);
        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-3')->count());
        $this->sandboxWorkspacesService->killDetachedExec('space-3', $sandboxDetachedExec->sandboxId, 'x_404');
    }

    public function testTheSaveAfterTheEndWritesTheStoreAndDropsTheMark(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $sandboxDetachedExec = $this->sandboxWorkspacesService->runShellCommandDetachable('space-3', 'conversation-1', 'sleep 40', 600, 30)->detachedExec;
        $fakeService->sandboxesById[$sandboxDetachedExec->sandboxId]['files']['out/built.txt'] = "built\n";
        $fakeService->finishExec($sandboxDetachedExec->execId, ['status' => 'OK', 'exitCode' => 0]);

        $sandboxWorkspaceSyncResult = $this->sandboxWorkspacesService->saveAfterDetachedExec('space-3', $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->execId, 'conversation-1');

        self::assertNotNull($sandboxWorkspaceSyncResult);
        self::assertSame(['out/built.txt'], array_map(static fn($change): string => $change->path, array_values(array_filter($sandboxWorkspaceSyncResult->changes, static fn($change): bool => $change->change === SandboxWorkspaceSyncResult::CHANGE_NEW))));
        self::assertTrue($this->sandboxWorkspacesService->getSavedManifestFromStore('space-3')->files->hasPath('out/built.txt'), 'saved to the store in this process');
        self::assertSame([], $this->sandboxWorkspacesService->startedFlushProcesses, 'no detached flush');
        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-3')->count());
        self::assertNull($this->sandboxWorkspacesService->inMemorySandboxCache->get('sandboxWorkspace.lock.sync.space-3'), 'the save lock is free again');

        self::assertNull($this->sandboxWorkspacesService->saveAfterDetachedExec('space-3', 'sbx_other', $sandboxDetachedExec->execId, 'conversation-1'), 'another session: nothing saved');
    }

    protected function markSessionUnusedForAnHour(string $workspaceKey): void
    {
        $sandboxSession = $this->sandboxWorkspacesService->findSession($workspaceKey);
        $sandboxSession->lastUsedAt = time() - 3600;
        $this->sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.session.' . $workspaceKey, $sandboxSession->toArray());
    }

    protected function claimSession(string $workspaceKey): \DDD\Domain\AI\Entities\Sandboxes\SandboxSession
    {
        $this->sandboxWorkspacesService->readWorkspaceFileBytes($workspaceKey, 'NOTES.md');
        return $this->sandboxWorkspacesService->findSession($workspaceKey);
    }
}
