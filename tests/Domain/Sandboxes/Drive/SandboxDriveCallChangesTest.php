<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChange;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyEntry;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFile;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFiles;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use DDD\Tests\AgentSandbox\Fakes\LimitedSandboxCallChangesService;
use PHPUnit\Framework\TestCase;
use stdClass;

/**
 * The typed changes of a call in a drive workspace, on fakes: the union of the paths seen before and now, the content
 * before from the state seen or the base version, the texts under the limits of the call, the folders a call created,
 * commits that move the base, and that the lines of the answer are the same with and without the record.
 */
class SandboxDriveCallChangesTest extends TestCase
{
    public function testACallAnswersTypedChangesAndTheLinesOfTheAnswerStayTheSame(): void
    {
        $firstContent = "a;b\n1;2\n";
        $secondContent = "a;b\n1;3\n";
        $statuses = [
            ['changes' => [$this->buildStatusChange('out/new/report.csv', 'added', $firstContent)]],
            ['changes' => [$this->buildStatusChange('out/new/report.csv', 'added', $secondContent)]],
        ];
        $recordingStore = $this->buildStore(true);
        $recordingStore->driveFolders = ['out'];
        $plainStore = $this->buildStore(false);
        $recordingStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = $statuses;
        $plainStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = $statuses;

        $recordedFirst = $this->syncCall($recordingStore, ['out/new/report.csv' => $firstContent]);
        $plainFirst = $this->syncCall($plainStore, ['out/new/report.csv' => $firstContent]);
        $recordingStore->fakeDriveRunnerClientService->driveBlobsBySha256[hash('sha256', $firstContent)] = $firstContent;
        $lookupsAfterFirstCall = $recordingStore->folderLookups;
        $recordedSecond = $this->syncCall($recordingStore, ['out/new/report.csv' => $secondContent]);
        $plainSecond = $this->syncCall($plainStore, ['out/new/report.csv' => $secondContent]);

        self::assertEquals($plainFirst->changes, $recordedFirst->changes, 'the lines of the first answer');
        self::assertEquals($plainSecond->changes, $recordedSecond->changes, 'the lines of the second answer');
        self::assertSame($plainFirst->toLlmLine(), $recordedFirst->toLlmLine());
        self::assertSame($plainSecond->toLlmLine(), $recordedSecond->toLlmLine());
        self::assertNull($plainFirst->driveChanges, 'no typed changes without a record');
        self::assertSame([], $plainStore->fakeDriveRunnerClientService->filePathsReadWithin, 'and no read for them');
        self::assertSame([], $plainStore->fakeDriveRunnerClientService->driveBlobsRead);

        $firstChanges = $recordedFirst->driveChanges->getElements();
        self::assertSame([SandboxDriveChange::CHANGE_DIRECTORY_CREATED, SandboxDriveChange::CHANGE_ADDED], array_map(static fn(SandboxDriveChange $change): string => $change->changeType, array_values($firstChanges)));
        self::assertSame('out/new', array_values($firstChanges)[0]->path, 'out is in the drive, out/new came with the file');
        self::assertSame(SandboxDriveChange::DIFF_STATE_NONE, array_values($firstChanges)[0]->diffState);
        $added = array_values($firstChanges)[1];
        self::assertSame('out/new/report.csv', $added->path);
        self::assertSame(SandboxDriveChange::MOUNT_KIND_OWN_DRIVE, $added->mountKind);
        self::assertSame(TestableSandboxDriveWorkspaceStoreService::OWN_DRIVE_SPACE_ID, $added->driveSpaceId);
        self::assertNull($added->sha256Before);
        self::assertSame(hash('sha256', $firstContent), $added->sha256After);
        self::assertSame(strlen($firstContent), $added->sizeBytes);
        self::assertNull($added->textBefore);
        self::assertSame($firstContent, $added->textAfter);
        self::assertNull($added->diffState, 'the texts decide');

        $secondChanges = array_values($recordedSecond->driveChanges->getElements());
        self::assertCount(1, $secondChanges, 'the folder is not new a second time');
        self::assertSame($lookupsAfterFirstCall, $recordingStore->folderLookups, 'and the drive is not asked again');
        self::assertSame(SandboxDriveChange::CHANGE_MODIFIED, $secondChanges[0]->changeType, 'against the base it is still new, the call changed it');
        self::assertSame(hash('sha256', $firstContent), $secondChanges[0]->sha256Before);
        self::assertSame(strlen($firstContent), $secondChanges[0]->sizeBefore);
        self::assertSame($firstContent, $secondChanges[0]->textBefore, 'the snapshot of the last save');
        self::assertSame($secondContent, $secondChanges[0]->textAfter);

        $seenEntry = $recordingStore->getSeenState('space-3')['out/new/report.csv'];
        self::assertSame(hash('sha256', $secondContent), $seenEntry['sha256']);
        self::assertSame(strlen($secondContent), $seenEntry['size']);
        self::assertSame('added', $seenEntry['kind']);
    }

    public function testTheFirstChangeOfACommittedFileIsComparedWithItsBaseVersion(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveVersionsService->addVersion(31, "old\n");
        $driveStore->fakeDriveRunnerClientService->driveBlobsBySha256[hash('sha256', "old\n")] = "old\n";
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [
            $this->buildStatusChange('NOTES.md', 'modified', "new\n", ['baseVersionId' => 31, 'nodeId' => 11]),
        ]]];

        $change = array_values($this->syncCall($driveStore, ['NOTES.md' => "new\n"])->driveChanges->getElements())[0];

        self::assertSame(SandboxDriveChange::CHANGE_MODIFIED, $change->changeType);
        self::assertSame(hash('sha256', "old\n"), $change->sha256Before);
        self::assertSame(4, $change->sizeBefore);
        self::assertSame(31, $change->previousDriveFileVersionId);
        self::assertSame(11, $change->driveNodeId);
        self::assertNull($change->driveFileVersionId, 'filled when the change is committed');
        self::assertSame("old\n", $change->textBefore);
        self::assertSame("new\n", $change->textAfter);
        self::assertSame([], $driveStore->folderLookups, 'no folder is new without a new file');
    }

    public function testWithoutTheSnapshotOfTheLastCallTheChangeIsComparedWithTheCommittedBase(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveVersionsService->addVersion(31, "base\n");
        $driveStore->fakeDriveRunnerClientService->driveBlobsBySha256[hash('sha256', "base\n")] = "base\n";
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [
            ['changes' => [$this->buildStatusChange('NOTES.md', 'modified', "first\n", ['baseVersionId' => 31])]],
            ['changes' => [$this->buildStatusChange('NOTES.md', 'modified', "second\n", ['baseVersionId' => 31])]],
        ];
        $this->syncCall($driveStore, ['NOTES.md' => "first\n"]);

        $change = array_values($this->syncCall($driveStore, ['NOTES.md' => "second\n"])->driveChanges->getElements())[0];

        self::assertSame(hash('sha256', "base\n"), $change->sha256Before, 'the base is named as what the change is compared with');
        self::assertSame(5, $change->sizeBefore);
        self::assertSame("base\n", $change->textBefore);
        self::assertSame("second\n", $change->textAfter);
    }

    public function testAPathThatLeftTheStatusWentBackToItsBaseOrIsGone(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveVersionsService->addVersion(31, "base\n");
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [
            ['changes' => [
                $this->buildStatusChange('a.txt', 'modified', "changed\n", ['baseVersionId' => 31, 'nodeId' => 11]),
                $this->buildStatusChange('b.txt', 'added', "scratch\n"),
                $this->buildStatusChange('c.txt', 'deleted', '', ['baseVersionId' => 31, 'nodeId' => 12]),
            ]],
            ['changes' => []],
        ];
        $this->syncCall($driveStore, ['a.txt' => "changed\n", 'b.txt' => "scratch\n"]);
        $driveStore->fakeDriveRunnerClientService->driveBlobsBySha256[hash('sha256', "changed\n")] = "changed\n";
        $driveStore->fakeDriveRunnerClientService->driveBlobsBySha256[hash('sha256', "scratch\n")] = "scratch\n";
        $flushesBefore = count($driveStore->testableSandboxWorkspacesService->startedFlushProcesses);

        $syncResult = $this->syncCall($driveStore, ['a.txt' => "base\n", 'c.txt' => "base\n"], ['b.txt']);

        self::assertSame([], $syncResult->changes, 'the answer names nothing, as before');
        self::assertCount($flushesBefore, $driveStore->testableSandboxWorkspacesService->startedFlushProcesses, 'and nothing is saved for it');
        $changesByPath = $this->indexByPath($syncResult);
        self::assertSame(SandboxDriveChange::CHANGE_MODIFIED, $changesByPath['a.txt']->changeType);
        self::assertSame(hash('sha256', "changed\n"), $changesByPath['a.txt']->sha256Before);
        self::assertSame(hash('sha256', "base\n"), $changesByPath['a.txt']->sha256After);
        self::assertSame("changed\n", $changesByPath['a.txt']->textBefore);
        self::assertSame("base\n", $changesByPath['a.txt']->textAfter);
        self::assertSame(SandboxDriveChange::CHANGE_DELETED, $changesByPath['b.txt']->changeType, 'a file never committed that is gone');
        self::assertSame(hash('sha256', "scratch\n"), $changesByPath['b.txt']->sha256Before);
        self::assertNull($changesByPath['b.txt']->sha256After);
        self::assertSame("scratch\n", $changesByPath['b.txt']->textBefore);
        self::assertSame(SandboxDriveChange::CHANGE_ADDED, $changesByPath['c.txt']->changeType, 'the deleted file is back');
        self::assertSame("base\n", $changesByPath['c.txt']->textAfter);
        self::assertSame([], $driveStore->getSeenState('space-3'));
    }

    public function testACommitMovesTheBaseAndIsNoChangeOfTheNextCall(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [
            ['changes' => [$this->buildStatusChange('a.txt', 'added', "kept\n"), $this->buildStatusChange('b.txt', 'added', "also\n")]],
            ['changes' => []],
        ];
        $this->syncCall($driveStore, ['a.txt' => "kept\n", 'b.txt' => "also\n"]);
        // a commit outside a call (the turn end): only a.txt reaches the listener's note, b.txt is found by its content
        $driveStore->testableSandboxWorkspacesService->setCallContext(null);
        $committedFile = $this->buildCommittedFile('a.txt', "kept\n", 40, null, DriveWorkingCopyEntry::CHANGE_ADDED);
        $driveStore->noteCommittedFiles($driveStore->getWorkingCopyOfKey('space-3'), $this->buildCommitResult($committedFile));

        self::assertArrayNotHasKey('a.txt', $driveStore->getSeenState('space-3'), 'the committed content left the state seen');
        self::assertArrayHasKey('b.txt', $driveStore->getSeenState('space-3'));
        self::assertSame('space-3', $driveStore->completedCommits[0]['workspaceKey']);
        self::assertSame([$committedFile], $driveStore->completedCommits[0]['files']->getElements(), 'the records of that content get the version');

        $driveStore->testableSandboxWorkspacesService->setCallContext($this->buildCallContext(true));
        $driveStore->fakeDriveRunnerClientService->filePathsReadWithin = [];
        $syncResult = $this->syncCall($driveStore, []);

        self::assertSame(0, $syncResult->driveChanges->count(), 'neither the noted commit nor a base that moved to the content seen is a change');
        self::assertSame(['b.txt'], $driveStore->fakeDriveRunnerClientService->filePathsReadWithin, 'b.txt was read once to tell');
    }

    public function testACommitOfOtherContentLeavesTheStateSeen(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [$this->buildStatusChange('a.txt', 'added', "newer\n")]]];
        $this->syncCall($driveStore, ['a.txt' => "newer\n"]);

        $driveStore->noteCommittedFiles($driveStore->getWorkingCopyOfKey('space-3'), $this->buildCommitResult($this->buildCommittedFile('a.txt', "older\n", 40, null, DriveWorkingCopyEntry::CHANGE_ADDED)));

        self::assertArrayHasKey('a.txt', $driveStore->getSeenState('space-3'), 'the file differs from what was committed: the next status still names it');
    }

    public function testAFileCommittedInsideTheCallIsAChangeWithItsVersion(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveVersionsService->addVersion(40, "before\n");
        $driveStore->versionContentsById[40] = "before\n";
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [
            ['changes' => [$this->buildStatusChange('seen.txt', 'added', "seen\n")]],
            ['changes' => []],
        ];
        $this->syncCall($driveStore, ['seen.txt' => "seen\n"]);
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxSession = $sandboxWorkspacesService->ensureSession('space-3');
        $this->putFiles($driveStore, $sandboxSession, ['c.txt' => "after\n"]);
        // `drive commit` inside the command: one file an earlier call saw, one the running call wrote
        $driveStore->noteCommittedFiles($driveStore->getWorkingCopyOfKey('space-3'), $this->buildCommitResult(
            $this->buildCommittedFile('seen.txt', "seen\n", 50, null, DriveWorkingCopyEntry::CHANGE_ADDED),
            $this->buildCommittedFile('c.txt', "after\n", 41, 40, DriveWorkingCopyEntry::CHANGE_MODIFIED)
        ));

        $changes = array_values($sandboxWorkspacesService->syncWorkspace($sandboxSession, 'conversation-5')->driveChanges->getElements());

        self::assertCount(1, $changes, 'the content an earlier call saw is its record, not a second one');
        self::assertSame('c.txt', $changes[0]->path);
        self::assertSame(SandboxDriveChange::CHANGE_MODIFIED, $changes[0]->changeType);
        self::assertSame(41, $changes[0]->driveFileVersionId);
        self::assertSame(40, $changes[0]->previousDriveFileVersionId);
        self::assertSame(hash('sha256', "before\n"), $changes[0]->sha256Before);
        self::assertSame("before\n", $changes[0]->textBefore, 'the runner holds the old base no longer: the drive answered');
        self::assertSame([40], $driveStore->versionContentsRead);
        self::assertSame("after\n", $changes[0]->textAfter);
    }

    public function testTheLimitsOfACallLeaveChangesWithoutTexts(): void
    {
        $driveStore = $this->buildStore(true);
        $limits = new LimitedSandboxCallChangesService();
        $limits->maxDiffedFilesPerCall = 2;
        $limits->textMaxBytesPerSide = 8;
        $driveStore->sandboxCallChangesService = $limits;
        $driveStore->driveFolders = ['out'];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [
            $this->buildStatusChange('out/a.txt', 'added', "a\n"),
            $this->buildStatusChange('out/sheet.xlsx', 'added', "PK\n"),
            $this->buildStatusChange('out/large.txt', 'added', "0123456789\n"),
            $this->buildStatusChange('out/b.txt', 'added', "b\n"),
            $this->buildStatusChange('out/c.txt', 'added', "c\n"),
        ]]];

        $changesByPath = $this->indexByPath($this->syncCall($driveStore, ['out/a.txt' => "a\n", 'out/sheet.xlsx' => "PK\n", 'out/large.txt' => "0123456789\n", 'out/b.txt' => "b\n", 'out/c.txt' => "c\n"]));

        self::assertSame("a\n", $changesByPath['out/a.txt']->textAfter);
        self::assertSame(SandboxDriveChange::DIFF_STATE_BINARY, $changesByPath['out/sheet.xlsx']->diffState);
        self::assertSame(SandboxDriveChange::DIFF_STATE_TOO_LARGE, $changesByPath['out/large.txt']->diffState);
        self::assertSame("b\n", $changesByPath['out/b.txt']->textAfter, 'a binary or large file takes none of the files of the call');
        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $changesByPath['out/c.txt']->diffState, 'the third text is past the files of the call');
        self::assertNull($changesByPath['out/c.txt']->textAfter);
        self::assertSame(hash('sha256', "c\n"), $changesByPath['out/c.txt']->sha256After, 'the facts stay');
        self::assertSame(['out/a.txt', 'out/b.txt'], $driveStore->fakeDriveRunnerClientService->filePathsReadWithin);
    }

    public function testACallWithoutTimeLeftReadsNothing(): void
    {
        $driveStore = $this->buildStore(true);
        $limits = new LimitedSandboxCallChangesService();
        $limits->diffTimeBudgetMilliseconds = 0;
        $driveStore->sandboxCallChangesService = $limits;
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [$this->buildStatusChange('a.txt', 'added', "a\n")]]];

        $change = array_values($this->syncCall($driveStore, ['a.txt' => "a\n"])->driveChanges->getElements())[0];

        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $change->diffState);
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->filePathsReadWithin);
    }

    public function testTheTextsAWriteHoldsAreTakenWithoutAReadOfTheRunner(): void
    {
        $driveStore = $this->buildStore(true);
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $driveStore->fakeDriveVersionsService->addVersion(31, "one\ntwo\n");
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [
            ['changes' => [$this->buildStatusChange('NOTES.md', 'modified', "one\n2\n", ['baseVersionId' => 31])]],
            ['changes' => [$this->buildStatusChange('NOTES.md', 'modified', "rewritten\n", ['baseVersionId' => 31])]],
        ];
        // an edit holds the text it read and the text it writes
        $sandboxWorkspacesService->noteTextsOfCallFile('space-3', 'NOTES.md', "one\ntwo\n", null);
        $editChange = array_values($sandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'NOTES.md', "one\n2\n", 'conversation-5')->syncResult->driveChanges->getElements())[0];

        self::assertSame("one\ntwo\n", $editChange->textBefore);
        self::assertSame("one\n2\n", $editChange->textAfter);
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->filePathsReadWithin);
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->driveBlobsRead);

        // a write that replaces a file reads it first, once, when asked to
        $sandboxWorkspacesService->setCallContext($this->buildCallContext(true));
        $sandboxWorkspacesService->requestTextBeforeWrite('space-3', 'NOTES.md', 6);
        $writeChange = array_values($sandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'NOTES.md', "rewritten\n", 'conversation-5')->syncResult->driveChanges->getElements())[0];

        self::assertSame("one\n2\n", $writeChange->textBefore, 'what the write replaced');
        self::assertSame(hash('sha256', "one\n2\n"), $writeChange->sha256Before);
        self::assertSame("rewritten\n", $writeChange->textAfter);
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->driveBlobsRead);
    }

    public function testAnEntryOfTheEarlierCacheFormIsReadAsSeen(): void
    {
        $driveStore = $this->buildStore(true);
        $statusChange = $this->buildStatusChange('a.txt', 'added', "a\n");
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [$statusChange]]];
        $driveStore->testableSandboxWorkspacesService->ensureSession('space-3');
        $driveStore->setSeenState('space-3', ['a.txt' => $driveStore::buildChangeSignature($statusChange), 'gone.txt' => 'added:abc:']);

        $syncResult = $this->syncCall($driveStore, ['a.txt' => "a\n"]);

        self::assertSame([], $syncResult->changes, 'the same signature is no change');
        self::assertSame(0, $syncResult->driveChanges->count(), 'and an entry without content facts makes no record');
        self::assertSame(hash('sha256', "a\n"), $driveStore->getSeenState('space-3')['a.txt']['sha256'], 'the state seen is kept in the new form');
    }

    public function testAMountedSpaceAndAScratchDriveAreNamed(): void
    {
        $driveStore = $this->buildStore(true);
        $driveStore->fakeDriveVersionsService->addVersion(31, "old\n");
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [
            $this->buildStatusChange('drivespaces/library/guide.md', 'modified', "new\n", ['baseVersionId' => 31]),
        ]]];

        $change = array_values($this->syncCall($driveStore, ['drivespaces/library/guide.md' => "new\n"])->driveChanges->getElements())[0];

        self::assertSame(SandboxDriveChange::MOUNT_KIND_SHARED_DRIVE, $change->mountKind);
        self::assertSame('library', $change->mountName);
        self::assertSame(TestableSandboxDriveWorkspaceStoreService::LIBRARY_SPACE_ID, $change->driveSpaceId);
        self::assertSame('guide.md', $change->path, 'the path inside the mount');

        $scratchStore = $this->buildStore(true);
        $scratchStore->scratchDriveSpaceIds['space-3'] = TestableSandboxDriveWorkspaceStoreService::OWN_DRIVE_SPACE_ID;
        $scratchStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [$this->buildStatusChange('a.txt', 'added', "a\n")]]];
        $scratchChange = array_values($this->syncCall($scratchStore, ['a.txt' => "a\n"])->driveChanges->getElements())[0];
        self::assertSame(SandboxDriveChange::MOUNT_KIND_SCRATCH, $scratchChange->mountKind);
    }

    protected function buildStore(bool $recordsFileChanges): TestableSandboxDriveWorkspaceStoreService
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $driveStore->testableSandboxWorkspacesService->setUploadInBackground(true);
        $driveStore->testableSandboxWorkspacesService->setCallContext($this->buildCallContext($recordsFileChanges));
        return $driveStore;
    }

    protected function buildCallContext(bool $recordsFileChanges): SandboxCallContext
    {
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'space-3';
        $sandboxCallContext->conversationKey = 'conversation-5';
        $sandboxCallContext->turnKey = 'turn-1';
        $sandboxCallContext->agentSpaceId = 3;
        $sandboxCallContext->callProvenance = $recordsFileChanges ? new stdClass() : null;
        $sandboxCallContext->recordsFileChanges = $recordsFileChanges;
        return $sandboxCallContext;
    }

    /**
     * One call: the session's files are set to what the command left, then the save step runs.
     *
     * @param array<string, string> $files the files the call left, by path
     * @param string[] $removedPaths
     */
    protected function syncCall(TestableSandboxDriveWorkspaceStoreService $driveStore, array $files, array $removedPaths = []): SandboxWorkspaceSyncResult
    {
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxSession = $sandboxWorkspacesService->ensureSession('space-3');
        $this->putFiles($driveStore, $sandboxSession, $files, $removedPaths);
        return $sandboxWorkspacesService->syncWorkspace($sandboxSession, 'conversation-5');
    }

    /**
     * @param array<string, string> $files
     * @param string[] $removedPaths
     */
    protected function putFiles(TestableSandboxDriveWorkspaceStoreService $driveStore, SandboxSession $sandboxSession, array $files, array $removedPaths = []): void
    {
        foreach ($files as $path => $content) {
            $driveStore->fakeDriveRunnerClientService->filesBySessionId[$sandboxSession->sessionId][$path] = $content;
        }
        foreach ($removedPaths as $removedPath) {
            unset($driveStore->fakeDriveRunnerClientService->filesBySessionId[$sandboxSession->sessionId][$removedPath]);
        }
    }

    /**
     * @param array<string, mixed> $facts
     * @return array<string, mixed>
     */
    protected function buildStatusChange(string $path, string $kind, string $content, array $facts = []): array
    {
        return ['path' => $path, 'kind' => $kind, 'sha256' => $kind === 'deleted' ? '' : hash('sha256', $content), 'size' => strlen($content), 'type' => 'file'] + $facts;
    }

    protected function buildCommittedFile(string $path, string $content, int $versionId, ?int $previousVersionId, string $changeKind): DriveWorkingCopyFile
    {
        $driveWorkingCopyFile = new DriveWorkingCopyFile();
        $driveWorkingCopyFile->path = $path;
        $driveWorkingCopyFile->driveNodeId = 100 + $versionId;
        $driveWorkingCopyFile->versionId = $versionId;
        $driveWorkingCopyFile->previousVersionId = $previousVersionId;
        $driveWorkingCopyFile->sha256 = hash('sha256', $content);
        $driveWorkingCopyFile->sizeBytes = strlen($content);
        $driveWorkingCopyFile->changeKind = $changeKind;
        return $driveWorkingCopyFile;
    }

    protected function buildCommitResult(DriveWorkingCopyFile ...$committedFiles): DriveCommitResult
    {
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = new DriveWorkingCopyFiles();
        foreach ($committedFiles as $committedFile) {
            $driveCommitResult->committedFiles->add($committedFile);
        }
        return $driveCommitResult;
    }

    /**
     * @return SandboxDriveChange[] the typed changes by path
     */
    protected function indexByPath(SandboxWorkspaceSyncResult $sandboxWorkspaceSyncResult): array
    {
        $changesByPath = [];
        foreach ($sandboxWorkspaceSyncResult->driveChanges->getElements() as $sandboxDriveChange) {
            $changesByPath[$sandboxDriveChange->path] = $sandboxDriveChange;
        }
        return $changesByPath;
    }
}
