<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\CloudDrive\Entities\Blobs\DriveBlob;
use DDD\Domain\CloudDrive\Entities\Content\DriveRestoreGrants;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyChanges;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFile;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFiles;
use DDD\Tests\AgentSandbox\Fakes\Drive\BatchGrantingFakeDriveContentGrantsService;
use DDD\Tests\AgentSandbox\Fakes\Drive\FakeDriveCallLog;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * What a shell call costs in drive calls (each fake call is one request of the real client): a first call in a space
 * of 900 files reads the base map and grants in one call each, copies only the small text files and leaves the
 * pictures not local; a repeat without a change and a pull of one changed file cost a small constant.
 */
class SandboxDriveRequestCountTest extends TestCase
{
    protected const int PICTURE_COUNT = 800;

    protected const int NOTE_COUNT = 100;

    protected TestableSandboxDriveWorkspaceStoreService $driveStore;

    protected function setUp(): void
    {
        parent::setUp();
        if (!class_exists(DriveRestoreGrants::class)) {
            $this->markTestSkipped('needs mgamadeus/ddd-clouddrive with restore grants of many blobs (I14B)');
        }
        $this->driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $this->driveStore->fakeDriveContentGrantsService = new BatchGrantingFakeDriveContentGrantsService();
        $this->driveStore->fakeDriveChangesService->newestChangeIdsBySpaceId = [7 => 40, 50 => 12];
        $ownWorkingCopy = $this->driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($this->driveStore->fakeDriveSpacesService->spacesById[7], 'space-3');
        $ownFiles = new DriveWorkingCopyFiles();
        for ($noteNumber = 1; $noteNumber <= static::NOTE_COUNT; $noteNumber++) {
            $driveWorkingCopyFile = $this->buildReleasedFile(7, 'notes/n' . $noteNumber . '.md', 1000 + $noteNumber, 'note ' . $noteNumber, 2048);
            $ownFiles->add($driveWorkingCopyFile);
        }
        for ($pictureNumber = 1; $pictureNumber <= static::PICTURE_COUNT; $pictureNumber++) {
            $driveWorkingCopyFile = $this->buildReleasedFile(7, 'pictures/p' . $pictureNumber . '.png', 5000 + $pictureNumber, 'picture ' . $pictureNumber, 1536 * 1024);
            $ownFiles->add($driveWorkingCopyFile);
        }
        $this->driveStore->fakeDriveWorkingCopiesService->baseMapsByWorkingCopyId[(int)$ownWorkingCopy->id] = $ownFiles;
        $libraryWorkingCopy = $this->driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($this->driveStore->fakeDriveSpacesService->spacesById[50], 'space-3~library');
        $libraryFiles = new DriveWorkingCopyFiles();
        for ($libraryNumber = 1; $libraryNumber <= 50; $libraryNumber++) {
            $driveWorkingCopyFile = $this->buildReleasedFile(50, 'guide' . $libraryNumber . '.md', 9000 + $libraryNumber, 'guide ' . $libraryNumber, 1024);
            $libraryFiles->add($driveWorkingCopyFile);
        }
        $this->driveStore->fakeDriveWorkingCopiesService->baseMapsByWorkingCopyId[(int)$libraryWorkingCopy->id] = $libraryFiles;
        $this->driveStore->testableSandboxWorkspacesService->setCallContext($this->buildCallContext('turn-1'));
        FakeDriveCallLog::reset();
    }

    public function testAFirstCallInALargeSpaceCostsAHandfulOfCallsAndCopiesOnlyTheTextFiles(): void
    {
        $this->driveStore->testableSandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'notes/n1.md');

        $callsByMethod = FakeDriveCallLog::countByMethod();
        // 21 measured: the own drive's claim and session bookkeeping (about 11) and 5 per mount (working copy, cursor,
        // base map, grants, acknowledgement), whatever the number of files (before: about 2.2 per file)
        self::assertLessThanOrEqual(22, FakeDriveCallLog::count(), 'the first call: ' . json_encode($callsByMethod));
        self::assertArrayNotHasKey(FakeDriveCallLogMethods::BLOB_FIND, $callsByMethod, 'no blob read per file');
        self::assertArrayNotHasKey(FakeDriveCallLogMethods::SINGLE_GRANT, $callsByMethod, 'no grant per file');
        self::assertSame(2, $callsByMethod[FakeDriveCallLogMethods::BATCH_GRANTS] ?? 0, 'one grant call for the own drive, one for the library');
        $driveClaimBlock = $this->driveStore->fakeDriveRunnerClientService->driveClaimBlocks[0];
        $entriesWithUrl = array_filter($driveClaimBlock['entries'], static fn(array $entry): bool => isset($entry['url']));
        $lazyEntries = array_filter($driveClaimBlock['entries'], static fn(array $entry): bool => ($entry['lazy'] ?? false) === true);
        self::assertCount(static::NOTE_COUNT, $entriesWithUrl, 'the small text files are copied');
        self::assertCount(static::PICTURE_COUNT, $lazyEntries, 'the pictures stay not local');
        foreach ($lazyEntries as $lazyEntry) {
            self::assertArrayNotHasKey('url', $lazyEntry);
        }
        self::assertSame(static::NOTE_COUNT + static::PICTURE_COUNT, count($driveClaimBlock['entries']), 'every file is listed');
    }

    public function testARepeatWithoutAChangeCostsAtMostThreeCalls(): void
    {
        $this->driveStore->testableSandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'notes/n1.md');
        FakeDriveCallLog::reset();

        $this->driveStore->testableSandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'notes/n2.md');

        self::assertLessThanOrEqual(3, FakeDriveCallLog::count(), 'the repeat: ' . json_encode(FakeDriveCallLog::countByMethod()));
    }

    public function testAPullOfOneChangedFileCostsASmallConstant(): void
    {
        $this->driveStore->testableSandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'notes/n1.md');
        $ownWorkingCopy = $this->driveStore->getWorkingCopyOfKey('space-3');
        $driveWorkingCopyChanges = new DriveWorkingCopyChanges();
        $driveWorkingCopyChanges->toCursor = 41;
        $driveWorkingCopyChanges->changedFiles = new DriveWorkingCopyFiles();
        $driveWorkingCopyFile = $this->buildReleasedFile(7, 'pictures/p1.png', 5001, 'picture 1 v2', 1536 * 1024);
        $driveWorkingCopyChanges->changedFiles->add($driveWorkingCopyFile);
        $this->driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[(int)$ownWorkingCopy->id][] = $driveWorkingCopyChanges;
        $this->driveStore->fakeDriveWorkingCopiesService->requestPull($ownWorkingCopy);
        FakeDriveCallLog::reset();

        $this->driveStore->testableSandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'notes/n2.md');

        self::assertLessThanOrEqual(10, FakeDriveCallLog::count(), 'the pull: ' . json_encode(FakeDriveCallLog::countByMethod()));
        $pullBodies = $this->driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull');
        self::assertCount(1, $pullBodies);
        self::assertSame('pictures/p1.png', $pullBodies[0]['changes'][0]['path']);
        self::assertArrayHasKey('url', $pullBodies[0]['changes'][0], 'one changed file fits the eager window');
    }

    protected function buildReleasedFile(int $driveSpaceId, string $path, int $driveNodeId, string $content, int $sizeBytes): DriveWorkingCopyFile
    {
        $driveBlob = $this->driveStore->fakeDriveBlobsService->addBlob($driveSpaceId, hash('sha256', $content), $sizeBytes);
        $driveWorkingCopyFile = new DriveWorkingCopyFile();
        $driveWorkingCopyFile->path = $path;
        $driveWorkingCopyFile->driveNodeId = $driveNodeId;
        $driveWorkingCopyFile->versionId = $driveNodeId * 10 + (int)$driveBlob->id;
        $driveWorkingCopyFile->versionNumber = 1;
        $driveWorkingCopyFile->driveBlobId = (int)$driveBlob->id;
        $driveWorkingCopyFile->sha256 = hash('sha256', $content);
        $driveWorkingCopyFile->sizeBytes = $sizeBytes;
        $driveWorkingCopyFile->blobState = DriveBlob::STATE_RELEASED;
        return $driveWorkingCopyFile;
    }

    protected function buildCallContext(string $turnKey): SandboxCallContext
    {
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'space-3';
        $sandboxCallContext->conversationKey = 'conversation-5';
        $sandboxCallContext->turnKey = $turnKey;
        $sandboxCallContext->agentSpaceId = 3;
        return $sandboxCallContext;
    }
}
