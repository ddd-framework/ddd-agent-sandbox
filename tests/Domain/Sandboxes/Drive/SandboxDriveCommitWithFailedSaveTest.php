<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxDriveSaveIncompleteException;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * A file whose save fails never stops the commit of the other files of the workspace: the commit takes the others,
 * the failed file is reported as not saved (result, turn-end note, error log) and stays for the next save. Only when
 * every file fails does the save's error stand. Before, the first failed path made the save throw and no commit ran.
 */
class SandboxDriveCommitWithFailedSaveTest extends TestCase
{
    /** the failing file first: the fake answers the runner's uploads by position, so a later save of only it fails again */
    public const array FILES = ['out/zahl.txt' => '12345', 'out/a.txt' => 'first', 'out/c.txt' => 'third'];

    /**
     * @param array<int, array<string, mixed>> $uploadOutcomes
     */
    protected function recordThreeFiles(TestableSandboxDriveWorkspaceStoreService $driveStore, array $uploadOutcomes): void
    {
        $statusChanges = [];
        foreach (static::FILES as $path => $content) {
            $statusChanges[] = ['path' => $path, 'kind' => 'added', 'sha256' => hash('sha256', $content), 'size' => strlen($content), 'type' => 'file'];
        }
        $fakeRunner = $driveStore->fakeDriveRunnerClientService;
        $fakeRunner->driveAnswersByCall['status'] = [['changes' => $statusChanges]];
        $fakeRunner->driveAnswersByCall['stage'] = [['changes' => $statusChanges]];
        $fakeRunner->driveAnswersByCall['upload'] = [['uploads' => $uploadOutcomes]];
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'space-3';
        $sandboxCallContext->conversationKey = 'conversation-5';
        $sandboxCallContext->turnKey = 'turn-1';
        $sandboxCallContext->agentSpaceId = 3;
        $driveStore->testableSandboxWorkspacesService->setCallContext($sandboxCallContext);
        $driveStore->testableSandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'out/trigger.txt', 'x', 'conversation-5');
    }

    /** @return array<string, mixed> */
    protected static function buildFailedUpload(string $content): array
    {
        return ['sha256' => hash('sha256', $content), 'ok' => false, 'statusCode' => 500, 'error' => 'UPSTREAM_REFUSED'];
    }

    /** @return array<string, mixed> */
    protected static function buildOkUpload(string $content): array
    {
        return ['sha256' => hash('sha256', $content), 'ok' => true];
    }

    protected function commitNow(TestableSandboxDriveWorkspaceStoreService $driveStore): DriveCommitResult
    {
        $sandboxSession = $driveStore->testableSandboxWorkspacesService->findSession('space-3');
        return $driveStore->commitDriveChanges(
            $sandboxSession,
            $driveStore->findSessionState($sandboxSession),
            $driveStore->getWorkingCopyOfKey('space-3'),
            'Agent: test commit',
            null,
            null,
            'conversation-5'
        );
    }

    public function testOneFailedFileOfThreeNeverStopsTheCommitOfTheOtherTwoAndIsReported(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $this->recordThreeFiles($driveStore, [self::buildFailedUpload('12345'), self::buildOkUpload('first'), self::buildOkUpload('third')]);
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;

        $summaryLine = $sandboxWorkspacesService->commitAtTurnEnd('space-3', 'conversation-5', 0);

        $commitCalls = $driveStore->fakeDriveWorkingCopiesService->commitCalls;
        self::assertCount(1, $commitCalls, 'the turn end committed');
        self::assertSame(['out/a.txt', 'out/c.txt'], $commitCalls[0]['paths'], 'the two saved files, without the failed one');
        self::assertStringContainsString('refused: out/zahl.txt: not saved (UPSTREAM_REFUSED HTTP 500); the file stays in the workspace', (string)$summaryLine);
        $pendingNotes = $sandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5');
        self::assertCount(1, $pendingNotes);
        self::assertStringContainsString('out/zahl.txt: not saved (UPSTREAM_REFUSED HTTP 500)', $pendingNotes[0], 'the model learns which file is not saved');
        self::assertStringContainsString('everything else is committed', $pendingNotes[0]);
        $commitLogLines = array_values(array_filter($driveStore->loggedErrors, static fn(string $loggedError): bool => str_contains($loggedError, 'sandboxWorkspace.drive.commit')));
        self::assertNotSame([], $commitLogLines, 'the failure is in the error log');
        self::assertStringContainsString('1 path(s) not saved, committing the other 2', $commitLogLines[0]);
        self::assertNotNull($driveStore->fakeDriveWorkingCopiesService->findEntryByPath($driveStore->getWorkingCopyOfKey('space-3'), 'out/zahl.txt'), 'the failed file stays as a change of the workspace');
    }

    public function testWhenEveryFileFailsTheSaveErrorStands(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $this->recordThreeFiles($driveStore, [self::buildFailedUpload('12345'), self::buildFailedUpload('first'), self::buildFailedUpload('third')]);

        try {
            $this->commitNow($driveStore);
            self::fail('a save that sent nothing was committed');
        } catch (SandboxDriveSaveIncompleteException $sandboxDriveSaveIncompleteException) {
            self::assertSame(array_keys(static::FILES), $sandboxDriveSaveIncompleteException->failedPaths);
            self::assertStringStartsWith('The drive save failed for out/zahl.txt: UPSTREAM_REFUSED HTTP 500', $sandboxDriveSaveIncompleteException->getMessage());
        }
        self::assertSame([], $driveStore->fakeDriveWorkingCopiesService->commitCalls, 'nothing was committed');

        // the turn end never fails the turn: the failure comes back as a note, as before
        self::assertNull($driveStore->testableSandboxWorkspacesService->commitAtTurnEnd('space-3', 'conversation-5', 0));
        self::assertStringContainsString('the save at the end of the last turn failed', $driveStore->testableSandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5')[0]);
    }

    public function testTheFailedFileIsSavedAndCommittedOnceTheCauseIsGone(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $this->recordThreeFiles($driveStore, [self::buildFailedUpload('12345'), self::buildOkUpload('first'), self::buildOkUpload('third')]);
        $firstCommitResult = $this->commitNow($driveStore);
        self::assertCount(1, $firstCommitResult->refusedLines);
        $completedBeforeRetry = count($driveStore->fakeDriveBlobsService->completedBlobIds);

        // the cause is gone: the next save sends only the failed file, the commit takes every change again
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['upload'] = [['uploads' => [self::buildOkUpload('12345')]]];
        $secondCommitResult = $this->commitNow($driveStore);

        self::assertSame([], $secondCommitResult->refusedLines);
        $lastUploadBody = array_values(array_slice($driveStore->fakeDriveRunnerClientService->findDriveCallBodies('upload'), -1))[0];
        self::assertCount(1, $lastUploadBody['uploads'], 'only the file that failed is sent again');
        self::assertSame($completedBeforeRetry + 1, count($driveStore->fakeDriveBlobsService->completedBlobIds));
        self::assertNull($driveStore->fakeDriveWorkingCopiesService->commitCalls[1]['paths'], 'nothing failed: the commit takes every saved change as usual');
    }

    public function testANotSavedLineNamesThePathAndTheReason(): void
    {
        self::assertSame(
            'out/zahl.txt: not saved (UPSTREAM_REFUSED HTTP 500); the file stays in the workspace and is saved again by the next call or the turn end',
            TestableSandboxDriveWorkspaceStoreService::buildNotSavedLine('out/zahl.txt: UPSTREAM_REFUSED HTTP 500')
        );
    }
}
