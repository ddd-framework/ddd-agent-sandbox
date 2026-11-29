<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallChangeBudget;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChange;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChanges;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Services\Sandboxes\SandboxCallChangesService;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\RecordingSandboxFolderKnownCheck;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;
use RuntimeException;
use stdClass;

/**
 * The typed changes of a call: the limits that decide whether a text is read, the folders a call created, the changes
 * of a manifest workspace, and the recorder's drafts made of them.
 */
class SandboxCallChangesTest extends TestCase
{
    public function testATextIsReadOnlyWithinTheLimitsOfTheCall(): void
    {
        $sandboxCallChangesService = new SandboxCallChangesService();
        $readCount = 0;
        $readBefore = static function () use (&$readCount): string {
            $readCount++;
            return "old\n";
        };
        $readAfter = static function () use (&$readCount): string {
            $readCount++;
            return "new\n";
        };

        $modified = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'a.txt', "old\n", "new\n");
        $sandboxCallChangesService->readTextsOfChange($modified, SandboxCallChangeBudget::start(100, 5, 1000), $readBefore, $readAfter);
        self::assertSame(["old\n", "new\n", null], [$modified->textBefore, $modified->textAfter, $modified->diffState]);

        $binary = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'out/report.XLSX', "old\n", "new\n");
        $tooLarge = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'a.txt', "old\n", str_repeat('x', 101));
        $noFilesLeft = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'a.txt', "old\n", "new\n");
        $noTimeLeft = $this->buildChange(SandboxDriveChange::CHANGE_ADDED, 'a.txt', null, "new\n");
        $readCount = 0;
        $sandboxCallChangesService->readTextsOfChange($binary, SandboxCallChangeBudget::start(100, 5, 1000), $readBefore, $readAfter);
        $sandboxCallChangesService->readTextsOfChange($tooLarge, SandboxCallChangeBudget::start(100, 5, 1000), $readBefore, $readAfter);
        $sandboxCallChangesService->readTextsOfChange($noFilesLeft, SandboxCallChangeBudget::start(100, 0, 1000), $readBefore, $readAfter);
        $sandboxCallChangesService->readTextsOfChange($noTimeLeft, SandboxCallChangeBudget::start(100, 5, 0), $readBefore, $readAfter);
        self::assertSame(0, $readCount, 'none of them is read');
        self::assertSame(SandboxDriveChange::DIFF_STATE_BINARY, $binary->diffState);
        self::assertSame(SandboxDriveChange::DIFF_STATE_TOO_LARGE, $tooLarge->diffState);
        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $noFilesLeft->diffState);
        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $noTimeLeft->diffState);
    }

    public function testAFailedOrStaleReadLeavesTheChangeWithoutTexts(): void
    {
        $sandboxCallChangesService = new SandboxCallChangesService();
        $budget = SandboxCallChangeBudget::start(100, 10, 1000);

        $failed = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'a.txt', "old\n", "new\n");
        $sandboxCallChangesService->readTextsOfChange($failed, $budget, static fn(): string => throw new RuntimeException('the runner is gone'), static fn(): string => "new\n");
        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $failed->diffState, 'the failure is logged, the call goes on');

        $changedAgain = $this->buildChange(SandboxDriveChange::CHANGE_ADDED, 'a.txt', null, "new\n");
        $sandboxCallChangesService->readTextsOfChange($changedAgain, $budget, null, static fn(): string => "newer\n");
        self::assertSame(SandboxDriveChange::DIFF_STATE_UNAVAILABLE, $changedAgain->diffState, 'the file is not the content the change names any more');
        self::assertNull($changedAgain->textAfter);

        $deleted = $this->buildChange(SandboxDriveChange::CHANGE_DELETED, 'a.txt', "old\n", null);
        $sandboxCallChangesService->readTextsOfChange($deleted, $budget, static fn(): ?string => null, null);
        self::assertNull($deleted->diffState, 'a deleted file whose content is gone has nothing to show');

        $renamed = $this->buildChange(SandboxDriveChange::CHANGE_RENAMED, 'b.txt', "same\n", "same\n");
        $sandboxCallChangesService->readTextsOfChange($renamed, $budget, static fn(): string => "same\n", static fn(): string => "same\n");
        self::assertSame(SandboxDriveChange::DIFF_STATE_NONE, $renamed->diffState, 'a rename that left the content as it was');
    }

    public function testATextTheCallHoldsIsTakenAndTheContentBeforeIsItsOwn(): void
    {
        $sandboxCallChangesService = new SandboxCallChangesService();
        $change = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'a.txt', "seen earlier\n", "new\n");

        $sandboxCallChangesService->readTextsOfChange(
            $change,
            SandboxCallChangeBudget::start(100, 0, 0),
            static fn(): string => throw new RuntimeException('not read'),
            static fn(): string => throw new RuntimeException('not read'),
            "read before the write\n",
            "new\n"
        );

        self::assertSame("read before the write\n", $change->textBefore);
        self::assertSame(hash('sha256', "read before the write\n"), $change->sha256Before, 'what the call read itself is the content before');
        self::assertSame(strlen("read before the write\n"), $change->sizeBefore);
        self::assertSame("new\n", $change->textAfter);
        self::assertNull($change->diffState);
    }

    public function testTheFoldersACallCreatedAreNamedOnceTheHighestFirst(): void
    {
        $sandboxCallChangesService = new SandboxCallChangesService();
        $folderKnownCheck = new RecordingSandboxFolderKnownCheck(['out']);

        $createdDirectoryChanges = $sandboxCallChangesService->buildCreatedDirectoryChanges(
            ['out/2026/q4/report.csv', 'out/2026/q4/chart.png', 'out/2026/notes.md', 'out/top.md', 'README.md'],
            $folderKnownCheck
        );

        self::assertSame(['out/2026', 'out/2026/q4'], array_map(static fn(SandboxDriveChange $change): string => $change->path, $createdDirectoryChanges->getElements()));
        self::assertSame(['out', 'out/2026'], $folderKnownCheck->askedFolders, 'a folder below a new folder is not asked for');
        self::assertSame(SandboxDriveChange::CHANGE_DIRECTORY_CREATED, $createdDirectoryChanges->first()->changeType);
        self::assertSame(SandboxDriveChange::DIFF_STATE_NONE, $createdDirectoryChanges->first()->diffState);
        self::assertSame(['a', 'a/b'], SandboxCallChangesService::listParentFolders('a/b/c.txt'));
        self::assertSame([], SandboxCallChangesService::listParentFolders('c.txt'));
    }

    public function testAManifestWorkspaceAnswersTypedChangesAndTheSameLines(): void
    {
        $recordingService = $this->buildManifestService(true);
        $plainService = $this->buildManifestService(false);

        $recordedWrite = $recordingService->writeWorkspaceFileBytes('account-9', 'out/report.csv', "a;b\n", 'conversation-1')->syncResult;
        $plainWrite = $plainService->writeWorkspaceFileBytes('account-9', 'out/report.csv', "a;b\n", 'conversation-1')->syncResult;
        self::assertEquals($plainWrite->changes, $recordedWrite->changes);
        self::assertSame($plainWrite->toLlmLine(), $recordedWrite->toLlmLine());
        self::assertNull($plainWrite->driveChanges);
        $writeChanges = array_values($recordedWrite->driveChanges->getElements());
        self::assertSame([SandboxDriveChange::CHANGE_DIRECTORY_CREATED, SandboxDriveChange::CHANGE_ADDED], [$writeChanges[0]->changeType, $writeChanges[1]->changeType]);
        self::assertSame('out', $writeChanges[0]->path);
        self::assertSame(SandboxDriveChange::MOUNT_KIND_SCRATCH, $writeChanges[1]->mountKind);
        self::assertSame("a;b\n", $writeChanges[1]->textAfter, 'the text the write holds');
        self::assertSame([], $recordingService->fakeSandboxRunnerClientService->filePathsReadWithin);

        $recordingService->setCallContext($this->buildCallContext(true));
        $recordedEdit = $recordingService->writeWorkspaceFileBytes('account-9', 'NOTES.md', "# notes\nmore\n", 'conversation-1')->syncResult;
        $editChanges = array_values($recordedEdit->driveChanges->getElements());
        self::assertCount(1, $editChanges);
        self::assertSame(SandboxDriveChange::CHANGE_MODIFIED, $editChanges[0]->changeType);
        self::assertSame(hash('sha256', "# notes\n"), $editChanges[0]->sha256Before);
        self::assertSame("# notes\n", $editChanges[0]->textBefore, 'the stored content of the base manifest');
        self::assertSame("# notes\nmore\n", $editChanges[0]->textAfter);

        $recordingService->setCallContext($this->buildCallContext(true));
        $recordingService->flushPendingChanges('account-9');
        $recordedRemoval = $recordingService->runShellCommand('account-9', 'conversation-1', "rm -f -- 'NOTES.md'", 30, false)->syncResult;
        $removalChanges = array_values($recordedRemoval->driveChanges->getElements());
        self::assertSame(SandboxDriveChange::CHANGE_DELETED, $removalChanges[0]->changeType);
        self::assertSame("# notes\nmore\n", $removalChanges[0]->textBefore);
        self::assertNull($removalChanges[0]->sha256After);
    }

    public function testTheChangesBecomeTheRecordersDrafts(): void
    {
        $change = $this->buildChange(SandboxDriveChange::CHANGE_MODIFIED, 'out/a.txt', "old\n", "new\n");
        $change->mountKind = SandboxDriveChange::MOUNT_KIND_OWN_DRIVE;
        $change->driveSpaceId = 7;
        $change->driveNodeId = 11;
        $change->previousDriveFileVersionId = 31;
        $change->textBefore = "old\n";
        $change->textAfter = "new\n";
        $binary = $this->buildChange(SandboxDriveChange::CHANGE_ADDED, 'out/a.xlsx', null, 'PK');
        $binary->diffState = SandboxDriveChange::DIFF_STATE_BINARY;
        $sandboxDriveChanges = new SandboxDriveChanges();
        $sandboxDriveChanges->add($change);
        $sandboxDriveChanges->add($binary);

        $fileChangeDrafts = (new SandboxShellMCPPackage())->buildFileChangeDrafts($sandboxDriveChanges);

        self::assertSame('SANDBOX', $fileChangeDrafts[0]->source);
        self::assertSame(['MODIFIED', 'out/a.txt', 'OWN_DRIVE', 7, 11, 31], [$fileChangeDrafts[0]->changeType, $fileChangeDrafts[0]->path, $fileChangeDrafts[0]->mountKind, $fileChangeDrafts[0]->driveSpaceId, $fileChangeDrafts[0]->driveNodeId, $fileChangeDrafts[0]->previousDriveFileVersionId]);
        self::assertSame([4, 4, hash('sha256', "old\n"), hash('sha256', "new\n")], [$fileChangeDrafts[0]->sizeBefore, $fileChangeDrafts[0]->sizeAfter, $fileChangeDrafts[0]->sha256Before, $fileChangeDrafts[0]->sha256After]);
        self::assertSame(["old\n", "new\n", null, null], [$fileChangeDrafts[0]->textBefore, $fileChangeDrafts[0]->textAfter, $fileChangeDrafts[0]->diffState, $fileChangeDrafts[0]->isBinary]);
        self::assertSame(['BINARY', true], [$fileChangeDrafts[1]->diffState, $fileChangeDrafts[1]->isBinary]);
    }

    public function testNothingIsAskedForWithoutACallThatRecordsItsChanges(): void
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        self::assertFalse($sandboxWorkspacesService->isCallChangeDetailWanted('account-9'), 'a console sets no context');
        $sandboxWorkspacesService->setCallContext($this->buildCallContext(false));
        self::assertFalse($sandboxWorkspacesService->isCallChangeDetailWanted('account-9'));
        $sandboxWorkspacesService->noteTextsOfCallFile('account-9', 'a.txt', 'before', 'after');
        self::assertSame([null, null], [$sandboxWorkspacesService->findKnownTextsOfCallFile('a.txt')->textBefore, $sandboxWorkspacesService->findKnownTextsOfCallFile('a.txt')->textAfter]);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext(true));
        self::assertTrue($sandboxWorkspacesService->isCallChangeDetailWanted('account-9'));
        self::assertFalse($sandboxWorkspacesService->isCallChangeDetailWanted('account-10'), 'only the workspace of the call');
        $sandboxWorkspacesService->noteTextsOfCallFile('account-9', 'a.txt', 'before', null);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext(true));
        self::assertSame([null, null], [$sandboxWorkspacesService->findKnownTextsOfCallFile('a.txt')->textBefore, $sandboxWorkspacesService->findKnownTextsOfCallFile('a.txt')->textAfter], 'the texts of a call end with it');
    }

    protected function buildManifestService(bool $recordsFileChanges): TestableSandboxWorkspacesService
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $sandboxWorkspacesService->setUploadInBackground(true);
        $sandboxWorkspacesService->createWorkspaceFromFiles('account-9', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext($recordsFileChanges));
        return $sandboxWorkspacesService;
    }

    protected function buildCallContext(bool $recordsFileChanges): SandboxCallContext
    {
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'account-9';
        $sandboxCallContext->conversationKey = 'conversation-1';
        $sandboxCallContext->callProvenance = $recordsFileChanges ? new stdClass() : null;
        $sandboxCallContext->recordsFileChanges = $recordsFileChanges;
        return $sandboxCallContext;
    }

    protected function buildChange(string $changeType, string $path, ?string $contentBefore, ?string $contentAfter): SandboxDriveChange
    {
        $sandboxDriveChange = new SandboxDriveChange();
        $sandboxDriveChange->changeType = $changeType;
        $sandboxDriveChange->path = $path;
        $sandboxDriveChange->sha256Before = $contentBefore !== null ? hash('sha256', $contentBefore) : null;
        $sandboxDriveChange->sizeBefore = $contentBefore !== null ? strlen($contentBefore) : null;
        $sandboxDriveChange->sha256After = $contentAfter !== null ? hash('sha256', $contentAfter) : null;
        $sandboxDriveChange->sizeBytes = $contentAfter !== null ? strlen($contentAfter) : null;
        return $sandboxDriveChange;
    }
}
