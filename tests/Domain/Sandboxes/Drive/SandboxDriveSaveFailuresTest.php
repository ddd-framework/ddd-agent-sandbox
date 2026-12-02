<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\Drive\SandboxDriveMigrationReport;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveMigrationService;
use DDD\Domain\CloudDrive\Entities\Spaces\DriveSpace;
use DDD\Domain\CloudDrive\Exceptions\DriveServiceNotFoundException;
use DDD\Domain\CloudDrive\Exceptions\DriveServiceUnavailableException;
use DDD\Domain\CloudDrive\Services\DriveWorkingCopiesService;
use DDD\Infrastructure\Exceptions\InternalErrorException;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;
use RuntimeException;

/**
 * Failures of the drive save stay with their path: a 409 of one path, a failed completion of one blob or a content
 * shared by two paths never costs the other paths their save; more changes than one I8 call takes are staged in
 * chunks. The scratch lookup tells "no scratch drive" (404) from a failure. The migration goes on after a failing
 * workspace. The package writes no `error_log`.
 */
class SandboxDriveSaveFailuresTest extends TestCase
{
    public function testMoreChangesThanOneStageCallTakesAreStagedInChunks(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $statusChanges = [];
        for ($index = 0; $index <= DriveWorkingCopiesService::MAX_STAGED_CHANGES; $index++) {
            $statusChanges[] = ['path' => 'old/file-' . $index . '.txt', 'kind' => 'deleted', 'type' => 'file'];
        }
        $this->recordChanges($driveStore, $statusChanges, []);

        $driveStore->testableSandboxWorkspacesService->flushPendingChanges('space-3');

        $stagedChangeCalls = $driveStore->fakeDriveWorkingCopiesService->stagedChangeCalls;
        self::assertCount(2, $stagedChangeCalls);
        self::assertSame(DriveWorkingCopiesService::MAX_STAGED_CHANGES, $stagedChangeCalls[0]->count());
        self::assertSame(1, $stagedChangeCalls[1]->count());
    }

    public function testAConflictOfOnePathFailsThatPathOnlyAndTheOthersAreSaved(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $driveStore->fakeDriveWorkingCopiesService->conflictPaths = ['trashed/a.txt'];
        $goodSha256 = hash('sha256', 'good');
        $this->recordChanges($driveStore, [
            ['path' => 'trashed/a.txt', 'kind' => 'added', 'sha256' => hash('sha256', 'locked'), 'size' => 6, 'type' => 'file'],
            ['path' => 'out/b.txt', 'kind' => 'added', 'sha256' => $goodSha256, 'size' => 4, 'type' => 'file'],
        ], [['sha256' => $goodSha256, 'ok' => true]]);

        $failure = $this->flushAndCatch($driveStore);

        self::assertNotNull($failure, 'the failed path is reported');
        self::assertStringContainsString('trashed/a.txt', $failure->getMessage());
        self::assertStringContainsString('[FOLDER_TRASHED]', $failure->getMessage(), 'the reason code of the 409 stays with its path');
        self::assertStringNotContainsString('out/b.txt', $failure->getMessage());
        self::assertCount(1, $driveStore->fakeDriveBlobsService->completedBlobIds, 'the other path is uploaded and completed');
        self::assertNotNull($driveStore->fakeDriveWorkingCopiesService->findEntryByPath($driveStore->getWorkingCopyOfKey('space-3'), 'out/b.txt'));
    }

    public function testTwoPathsWithTheSameContentBothComplete(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sha256 = hash('sha256', 'same');
        $this->recordChanges($driveStore, [
            ['path' => 'a/copy.txt', 'kind' => 'added', 'sha256' => $sha256, 'size' => 4, 'type' => 'file'],
            ['path' => 'b/copy.txt', 'kind' => 'added', 'sha256' => $sha256, 'size' => 4, 'type' => 'file'],
        ], [['sha256' => $sha256, 'ok' => true], ['sha256' => $sha256, 'ok' => true]]);

        $driveStore->testableSandboxWorkspacesService->flushPendingChanges('space-3');

        $uploadBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('upload')[0];
        self::assertCount(2, $uploadBody['uploads'], 'one upload per staged blob');
        self::assertCount(2, array_unique($driveStore->fakeDriveBlobsService->completedBlobIds), 'both blobs are completed');
    }

    public function testEveryUploadCarriesTheTokenOfItsOwnBlobFromTheCurrentAnswer(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $firstSha256 = hash('sha256', 'one');
        $secondSha256 = hash('sha256', 'two');
        $this->recordChanges($driveStore, [
            ['path' => 'out/one.txt', 'kind' => 'added', 'sha256' => $firstSha256, 'size' => 3, 'type' => 'file'],
            ['path' => 'out/two.txt', 'kind' => 'added', 'sha256' => $secondSha256, 'size' => 3, 'type' => 'file'],
        ], [['sha256' => $firstSha256, 'ok' => true], ['sha256' => $secondSha256, 'ok' => true]]);

        $driveStore->testableSandboxWorkspacesService->flushPendingChanges('space-3');

        $uploads = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('upload')[0]['uploads'];
        self::assertCount(2, $uploads);
        foreach ($uploads as $upload) {
            // the runner gets URL and token only; the blob id is in the URL
            self::assertSame(1, preg_match('~/blobs/(\d+)/~', (string)$upload['url'], $matches));
            self::assertStringEndsWith('-blob-' . $matches[1], (string)((array)$upload['headers'])['X-Drive-Token'], 'a token is bound to its blob (payload b)');
        }
    }

    public function testASinglePutOnACompletedUploadFailsItsPathWithTheReasonCode(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $doneSha256 = hash('sha256', 'done');
        $goodSha256 = hash('sha256', 'fine');
        $this->recordChanges($driveStore, [
            ['path' => 'out/done.txt', 'kind' => 'added', 'sha256' => $doneSha256, 'size' => 4, 'type' => 'file'],
            ['path' => 'out/fine.txt', 'kind' => 'added', 'sha256' => $goodSha256, 'size' => 4, 'type' => 'file'],
        ], [
            ['sha256' => $doneSha256, 'ok' => false, 'statusCode' => 409, 'error' => 'UPSTREAM_REFUSED', 'reasonCode' => 'UPLOAD_COMPLETED'],
            ['sha256' => $goodSha256, 'ok' => true],
        ]);

        $failure = $this->flushAndCatch($driveStore);

        self::assertNotNull($failure);
        self::assertStringContainsString('out/done.txt: UPSTREAM_REFUSED HTTP 409 [UPLOAD_COMPLETED]', $failure->getMessage());
        self::assertStringNotContainsString('out/fine.txt', $failure->getMessage());
        self::assertCount(1, $driveStore->fakeDriveBlobsService->completedBlobIds, 'the other path is completed');
    }

    public function testAFailedCompletionOfOneBlobStillCompletesTheOthers(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $firstSha256 = hash('sha256', 'first');
        $secondSha256 = hash('sha256', 'second');
        $this->recordChanges($driveStore, [
            ['path' => 'out/first.txt', 'kind' => 'added', 'sha256' => $firstSha256, 'size' => 5, 'type' => 'file'],
            ['path' => 'out/second.txt', 'kind' => 'added', 'sha256' => $secondSha256, 'size' => 6, 'type' => 'file'],
        ], [['sha256' => $firstSha256, 'ok' => true], ['sha256' => $secondSha256, 'ok' => true]]);
        // the blob ids the fake hands out start with the next one of the fake blob service
        $driveStore->fakeDriveWorkingCopiesService->failingCompletionBlobIds = [$this->findNextBlobId($driveStore)];

        $failure = $this->flushAndCatch($driveStore);

        self::assertNotNull($failure);
        self::assertStringContainsString('out/first.txt', $failure->getMessage());
        self::assertCount(1, $driveStore->fakeDriveBlobsService->completedBlobIds, 'the second blob is completed');
    }

    public function testOnlyANotFoundMeansNoScratchDriveAndAnyOtherFailureIsThrown(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $driveStore->usesScratchLookupOfTheStore = true;
        $driveStore->fakeDriveSpacesService->nextFindSpaceByKeyException = new DriveServiceNotFoundException('no space of the key');
        self::assertNull($driveStore->findScratchDriveSpace('eval-case-a-1234'));

        $driveStore->fakeDriveSpacesService->nextFindSpaceByKeyException = new DriveServiceUnavailableException('the drive service does not answer');
        $this->expectException(DriveServiceUnavailableException::class);
        $driveStore->findScratchDriveSpace('eval-case-b-1234');
    }

    public function testTheMigrationGoesOnAfterAFailingWorkspaceAndReportsIt(): void
    {
        $sandboxDriveMigrationService = new class extends SandboxDriveMigrationService {
            protected function findWorkspaceKeysToMigrate(?string $onlyWorkspaceKey): array
            {
                return ['space-1', 'space-2', 'space-3'];
            }

            protected function migrateManifestWorkspace(string $workspaceKey, bool $dryRun): SandboxDriveMigrationReport
            {
                if ($workspaceKey === 'space-2') {
                    throw new RuntimeException('the drive refused the upload');
                }
                $sandboxDriveMigrationReport = new SandboxDriveMigrationReport();
                $sandboxDriveMigrationReport->workspaceKey = $workspaceKey;
                $sandboxDriveMigrationReport->state = 'migrated';
                return $sandboxDriveMigrationReport;
            }
        };

        $sandboxDriveMigrationReports = $sandboxDriveMigrationService->migrateManifestWorkspaces(null, false);

        $statesByKey = [];
        foreach ($sandboxDriveMigrationReports->getElements() as $sandboxDriveMigrationReport) {
            $statesByKey[$sandboxDriveMigrationReport->workspaceKey] = $sandboxDriveMigrationReport->state;
        }
        self::assertSame('migrated', $statesByKey['space-1'] ?? null);
        self::assertSame('migrated', $statesByKey['space-3'] ?? null, 'the run goes on after the failure');
        self::assertStringStartsWith('failed: ', (string)($statesByKey['space-2'] ?? ''));
        self::assertStringContainsString('the drive refused the upload', (string)$statesByKey['space-2']);
    }

    public function testThePackageWritesNoErrorLog(): void
    {
        $sourceDirectory = dirname(__DIR__, 4) . '/src';
        $offendingFiles = [];
        foreach (new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($sourceDirectory, \FilesystemIterator::SKIP_DOTS)) as $sourceFile) {
            if (str_ends_with((string)$sourceFile, '.php') && preg_match('/\berror_log\s*\(/', (string)file_get_contents((string)$sourceFile)) === 1) {
                $offendingFiles[] = substr((string)$sourceFile, strlen($sourceDirectory) + 1);
            }
        }
        self::assertSame([], $offendingFiles);
    }

    /**
     * @param array<int, array<string, mixed>> $statusChanges
     * @param array<int, array<string, mixed>> $uploadOutcomes
     */
    protected function recordChanges(TestableSandboxDriveWorkspaceStoreService $driveStore, array $statusChanges, array $uploadOutcomes): void
    {
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => $statusChanges]];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['stage'] = [['changes' => $statusChanges]];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['upload'] = [['uploads' => $uploadOutcomes]];
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'space-3';
        $sandboxCallContext->conversationKey = 'conversation-5';
        $sandboxCallContext->turnKey = 'turn-1';
        $sandboxCallContext->agentSpaceId = 3;
        $sandboxWorkspacesService->setCallContext($sandboxCallContext);
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'out/trigger.txt', 'x', 'conversation-5');
    }

    protected function flushAndCatch(TestableSandboxDriveWorkspaceStoreService $driveStore): ?InternalErrorException
    {
        try {
            $driveStore->testableSandboxWorkspacesService->flushPendingChanges('space-3');
        } catch (InternalErrorException $internalErrorException) {
            return $internalErrorException;
        }
        return null;
    }

    protected function findNextBlobId(TestableSandboxDriveWorkspaceStoreService $driveStore): int
    {
        $probeBlob = $driveStore->fakeDriveBlobsService->addUploadingBlob(TestableSandboxDriveWorkspaceStoreService::OWN_DRIVE_SPACE_ID, hash('sha256', 'probe'), 1);
        return (int)$probeBlob->id + 1;
    }
}
