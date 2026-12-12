<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Infrastructure\Base\DateTime\DateTime;
use DDD\Domain\CloudDrive\Services\AI\External\ExternalDriveAgentStoreService;
use DDD\Domain\AI\Entities\Drives\AgentDriveMount;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Domain\CloudDrive\Entities\Blobs\DriveBlob;
use DDD\Domain\CloudDrive\Entities\AI\Mounts\DriveSpaceMount;
use DDD\Domain\CloudDrive\Entities\Spaces\DriveSpace;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;
use DDD\Domain\CloudDrive\Services\AI\CloudDriveAgentDriveStoreService;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyChanges;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyEntry;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFile;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFiles;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;
use RuntimeException;

/**
 * The drive store on fakes: which keys it serves, the claim, the pull at the first call of a turn and on the pull mark,
 * the replay of changes, the save after a call, the commit at the turn end with its conflicts, the CLI pause, release.
 */
class SandboxDriveWorkspaceStoreTest extends TestCase
{
    public function testExternalDriveMountsAreNeverMirroredIntoTheWorkspace(): void
    {
        $externalMount = new AgentDriveMount();
        $externalMount->spaceKey = 'external/5';
        $ownMount = new AgentDriveMount();
        $ownMount->spaceKey = 'agentSpace/13';

        self::assertSame(class_exists(ExternalDriveAgentStoreService::class), SandboxDriveWorkspaceStoreService::isExternalDriveMount($externalMount), 'an external mount is left out wherever external drives exist');
        self::assertFalse(SandboxDriveWorkspaceStoreService::isExternalDriveMount($ownMount), 'the own drive stays mirrored');
    }

    public function testItServesAgentSpaceKeysAndLeavesEveryOtherKeyToTheManifestStore(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        self::assertSame(SandboxDriveWorkspaceStoreService::STORE_NAME, $driveStore->getStoreName());
        self::assertTrue($driveStore->isLiveWorkspace('space-3'), 'a space key names its agent space');
        self::assertFalse($driveStore->isLiveWorkspace('account-9'));
        self::assertFalse($driveStore->isLiveWorkspace('system.preload'));
        self::assertFalse($driveStore->isLiveWorkspace('eval-case-1-1-x'), 'an eval key without a binding');
        $driveStore->noteCallContext($this->buildCallContext('eval-case-1-1-x', 'conversation-5', 't1', 3));
        self::assertTrue($driveStore->isLiveWorkspace('eval-case-1-1-x'), 'a call of the space bound the eval key');
        $driveStore->createWorkspaceFromFiles('eval-case-1-1-x', ['a.txt' => 'A']);
        self::assertFalse($driveStore->isLiveWorkspace('eval-case-1-1-x'), 'files made for the key keep it in the manifest store');
        self::assertSame('A', $driveStore->readBlob('eval-case-1-1-x', hash('sha256', 'A')));
        $driveStore->scratchDriveSpaceIds['eval-case-1-1-x'] = TestableSandboxDriveWorkspaceStoreService::OWN_DRIVE_SPACE_ID;
        self::assertTrue($driveStore->isLiveWorkspace('eval-case-1-1-x'), 'a scratch drive wins');
        $driveStore->createWorkspaceFromFiles('account-9', ['b.txt' => 'B']);
        self::assertSame(1, $driveStore->readManifest('account-9')->countFiles());
    }

    public function testAClaimSendsTheBaseMapWithRestoreUrlsAndTheLibraryMount(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $releasedBlob = $driveStore->fakeDriveBlobsService->addBlob(7, hash('sha256', 'notes'), 5);
        $driveStore->fakeDriveChangesService->newestChangeIdsBySpaceId = [7 => 40, 50 => 12];
        $ownWorkingCopy = $driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($driveStore->fakeDriveSpacesService->spacesById[7], 'space-3');
        $driveStore->fakeDriveWorkingCopiesService->baseMapsByWorkingCopyId[(int)$ownWorkingCopy->id] = $this->buildFiles($this->buildFile('NOTES.md', 21, 301, (int)$releasedBlob->id, hash('sha256', 'notes'), 5));
        $libraryWorkingCopy = $driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($driveStore->fakeDriveSpacesService->spacesById[50], 'space-3~library');
        $startScriptBlob = $driveStore->fakeDriveBlobsService->addBlob(50, hash('sha256', 'echo hi'), 7);
        $driveStore->fakeDriveWorkingCopiesService->baseMapsByWorkingCopyId[(int)$libraryWorkingCopy->id] = $this->buildFiles($this->buildFile('start.sh', 31, 401, (int)$startScriptBlob->id, hash('sha256', 'echo hi'), 7));
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));

        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'NOTES.md');

        $driveClaimBlock = $driveStore->fakeDriveRunnerClientService->driveClaimBlocks[0];
        self::assertSame(7, $driveClaimBlock['spaceId']);
        self::assertSame(40, $driveClaimBlock['cursor']);
        self::assertSame('NOTES.md', $driveClaimBlock['entries'][0]['path']);
        self::assertStringStartsWith('https://proxy.test/restore/' . $releasedBlob->id, $driveClaimBlock['entries'][0]['url']);
        self::assertStringContainsString('#driveToken=wc-token-' . $ownWorkingCopy->id . '-blob-', $driveClaimBlock['entries'][0]['url'], 'the working-copy token rides in the fragment, never on the wire');
        self::assertSame('library', $driveClaimBlock['mounts'][0]['name']);
        self::assertSame('READ_ONLY', $driveClaimBlock['mounts'][0]['mode']);
        self::assertSame('/workspace/drivespaces/library', $driveStore->fakeDriveRunnerClientService->driveClaimEnvironments[0]['SANDBOX_PRELOAD']);
        self::assertSame(40, (int)$ownWorkingCopy->changeCursor, 'the claim acknowledged the cursor of its base map');
        self::assertSame(12, (int)$libraryWorkingCopy->changeCursor);
        self::assertContains("sh '/workspace/drivespaces/library/start.sh'", $driveStore->fakeDriveRunnerClientService->executedCommands, 'the library start script ran once');
        $sandboxSession = $sandboxWorkspacesService->findSession('space-3');
        self::assertNotNull($driveStore->findSessionState($sandboxSession));
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull'), 'a fresh claim pulls nothing');
    }

    public function testThePullRunsAtTheFirstCallOfATurnAndAtTheNextCallWhenThePullMarkIsSet(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
        $queueChange = function (int $toCursor) use ($driveStore, $ownWorkingCopy): void {
            $changedBlob = $driveStore->fakeDriveBlobsService->addBlob(7, hash('sha256', 'v' . $toCursor), 2);
            $driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[(int)$ownWorkingCopy->id][] = $this->buildChanges($toCursor, $this->buildFile('report.csv', 22, 500 + $toCursor, (int)$changedBlob->id, hash('sha256', 'v' . $toCursor), 2));
        };

        $queueChange(41);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        self::assertSame([], $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull'), 'the same turn without a mark pulls nothing');

        $driveStore->fakeDriveWorkingCopiesService->requestPull($ownWorkingCopy);
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $pullBodies = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull');
        self::assertCount(1, $pullBodies, 'the pull mark pulls at the next call');
        self::assertSame('update', $pullBodies[0]['changes'][0]['op']);
        self::assertSame('report.csv', $pullBodies[0]['changes'][0]['path']);
        self::assertArrayHasKey('url', $pullBodies[0]['changes'][0]);
        self::assertSame(41, (int)$ownWorkingCopy->changeCursor);
        self::assertFalse($driveStore->fakeDriveWorkingCopiesService->isPullRequested($ownWorkingCopy), 'the mark is consumed');

        $queueChange(42);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-2', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        self::assertCount(2, $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull'), 'a new turn pulls');
        self::assertSame(42, (int)$ownWorkingCopy->changeCursor);
    }

    public function testAChangeStillBeingScannedIsSentWithoutContentAndHoldsTheCursor(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
        $scannedBlob = $driveStore->fakeDriveBlobsService->addBlob(7, hash('sha256', 'new'), 3, DriveBlob::STATE_PENDING);
        $removedFile = $this->buildFile('old.txt', 23, 600, null, hash('sha256', 'old'), 3);
        $removedFile->isRemoved = true;
        $scannedFile = $this->buildFile('report.csv', 22, 601, (int)$scannedBlob->id, hash('sha256', 'new'), 3);
        // the change carries its blob's state (I11); the wait polls the version's state (D5), never the blob
        $scannedFile->blobState = DriveBlob::STATE_PENDING;
        $driveStore->fakeDriveVersionsService->blobStatesByVersionId[601] = DriveBlob::STATE_PENDING;
        $driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[(int)$ownWorkingCopy->id][] = $this->buildChanges(
            45,
            $scannedFile,
            $removedFile
        );
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['pull'] = [['target' => '', 'applied' => ['old.txt'], 'needBlobs' => [['sha256' => hash('sha256', 'new'), 'paths' => ['report.csv']]]]];
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-2', 3));

        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        $pullBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull')[0];
        self::assertArrayNotHasKey('url', $pullBody['changes'][0], 'content still in the scan does not go into the sandbox');
        self::assertSame('delete', $pullBody['changes'][1]['op']);
        self::assertSame(0, (int)$ownWorkingCopy->changeCursor, 'the cursor stays: the next pull sends the change again');
        self::assertSame([601], $driveStore->fakeDriveVersionsService->stateLookups, 'one poll of the version state within the wait');
        $pendingNotes = $sandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5');
        self::assertStringContainsString('1 file(s) updated from the drive', implode("\n", $pendingNotes));
        self::assertStringContainsString('report.csv has a newer version in the drive that could not come in yet', implode("\n", $pendingNotes));
        self::assertSame(45, SandboxDriveWorkspaceStoreService::buildAcknowledgedCursor(40, 45, false));
        self::assertSame(40, SandboxDriveWorkspaceStoreService::buildAcknowledgedCursor(40, 45, true));
    }

    /**
     * A new file a download worker saved a moment ago: its blob may still be uploading, or the change carries no state
     * at all. The runner records a new path only with its content, so a pull that moved the cursor past such a change
     * would lose the path until its next version (`drive get` and `drive pull` would not know it). Every change sent
     * without content that can still come in holds the cursor; a blocked blob never comes in and does not.
     */
    public function testANewFileWhoseContentIsStillComingHoldsTheCursorWhateverItsState(): void
    {
        foreach ([
            'uploading, carried by the change' => [DriveBlob::STATE_UPLOADING, DriveBlob::STATE_UPLOADING, null, 0],
            'pending, no state carried or known' => [DriveBlob::STATE_PENDING, null, null, 0],
            'blocked: never comes in' => [DriveBlob::STATE_BLOCKED, DriveBlob::STATE_BLOCKED, DriveBlob::STATE_BLOCKED, 46],
            'uploading past its expiry: never comes in' => [DriveBlob::STATE_UPLOADING, DriveBlob::STATE_UPLOADING, null, 46, true],
        ] as $caseName => $case) {
            [$blobState, $carriedState, $versionState, $expectedCursor] = $case;
            $isUploadExpired = $case[4] ?? false;
            $driveStore = new TestableSandboxDriveWorkspaceStoreService();
            $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
            $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
            $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
            $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
            $downloadedBlob = $driveStore->fakeDriveBlobsService->addBlob(7, hash('sha256', 'logo'), 4, $blobState);
            if ($isUploadExpired) {
                $downloadedBlob->expiresAt = DateTime::fromTimestamp(time() - 60);
            }
            $downloadedFile = $this->buildFile('.agent/web/example.org/logo.svg', 31, 701, (int)$downloadedBlob->id, hash('sha256', 'logo'), 4);
            $downloadedFile->blobState = $carriedState;
            if ($versionState !== null) {
                $driveStore->fakeDriveVersionsService->blobStatesByVersionId[701] = $versionState;
            }
            $driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[(int)$ownWorkingCopy->id][] = $this->buildChanges(46, $downloadedFile);
            $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['pull'] = [['target' => '', 'needBlobs' => [['sha256' => hash('sha256', 'logo'), 'paths' => ['.agent/web/example.org/logo.svg']]]]];
            $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-2', 3));

            $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

            $pullBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull')[0];
            self::assertArrayNotHasKey('url', $pullBody['changes'][0], $caseName . ': no content goes into the sandbox yet');
            self::assertSame($expectedCursor, (int)$ownWorkingCopy->changeCursor, $caseName);
        }
    }

    /**
     * A web download saved into the own drive in this turn, its scan still running when the feed is read: the drive
     * gives the new file no sha256 before the release. The scan ends while the pull waits. The change goes out with
     * the content AND the hash read again from the released version; with an empty hash the runner records no entry,
     * the cursor would pass, and `drive get` / `drive pull` would not know the file in this turn.
     */
    public function testANewFileReleasedWhileThePullWaitsGoesOutWithItsHashAndContent(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
        $logoSha256 = hash('sha256', 'logo');
        $downloadedBlob = $this->addDownloadInScan($driveStore, $ownWorkingCopy->id, 46);
        $driveStore->whileWaitingForScan = static function () use ($driveStore, $downloadedBlob, $logoSha256): void {
            $downloadedBlob->state = DriveBlob::STATE_RELEASED;
            $downloadedBlob->sha256 = $logoSha256;
            $driveStore->fakeDriveVersionsService->versionsById[701]->sha256 = $logoSha256;
            $driveStore->fakeDriveVersionsService->blobStatesByVersionId[701] = DriveBlob::STATE_RELEASED;
        };
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-2', 3));

        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        $pullBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull')[0];
        self::assertSame('.agent/web/example.org/logo.png', $pullBody['changes'][0]['path']);
        self::assertSame($logoSha256, $pullBody['changes'][0]['sha256'], 'the hash of the released version, not the empty one of the feed');
        self::assertArrayHasKey('url', $pullBody['changes'][0]);
        self::assertSame(46, (int)$ownWorkingCopy->changeCursor);
    }

    /**
     * The same download still in the scan after the wait: a change without a hash is not sent (the runner could
     * neither check nor record it) and the cursor stays, so the next pull, here `drive pull` in the shell after the
     * scan ended, brings the file with its content.
     */
    public function testANewFileWithoutItsHashIsHeldUntilAPullAfterItsRelease(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
        $logoSha256 = hash('sha256', 'logo');
        $downloadedBlob = $this->addDownloadInScan($driveStore, $ownWorkingCopy->id, 46);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-2', 3));

        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        self::assertSame([], $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull'), 'no change without its hash');
        self::assertSame(0, (int)$ownWorkingCopy->changeCursor, 'the cursor stays before the download');

        $downloadedBlob->state = DriveBlob::STATE_RELEASED;
        $downloadedBlob->sha256 = $logoSha256;
        $driveStore->fakeDriveVersionsService->versionsById[701]->sha256 = $logoSha256;
        $driveStore->fakeDriveVersionsService->blobStatesByVersionId[701] = DriveBlob::STATE_RELEASED;
        $releasedFile = $this->buildFile('.agent/web/example.org/logo.png', 31, 701, (int)$downloadedBlob->id, $logoSha256, 4);
        $driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[(int)$ownWorkingCopy->id][] = $this->buildChanges(46, $releasedFile);
        $sessionState = $driveStore->findSessionState($sandboxWorkspacesService->findSession('space-3'));

        $driveStore->pullDrive($sandboxWorkspacesService->findSession('space-3'), $sessionState);

        $pullBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('pull')[0];
        self::assertSame($logoSha256, $pullBody['changes'][0]['sha256']);
        self::assertArrayHasKey('url', $pullBody['changes'][0]);
        self::assertSame(46, (int)$ownWorkingCopy->changeCursor);
    }

    /**
     * A web download of the own drive as the feed reads it while its scan runs: the newest version (701) and its blob
     * are known, the file's sha256 not yet (the drive sets it at the release)
     */
    protected function addDownloadInScan(TestableSandboxDriveWorkspaceStoreService $driveStore, int $workingCopyId, int $toCursor): DriveBlob
    {
        $downloadedBlob = $driveStore->fakeDriveBlobsService->addBlob(7, hash('sha256', 'logo'), 4, DriveBlob::STATE_PENDING);
        $downloadedBlob->sha256 = null;
        $downloadedVersion = $driveStore->fakeDriveVersionsService->addVersion(701, 'logo');
        $downloadedVersion->sha256 = null;
        $downloadedVersion->driveBlobId = (int)$downloadedBlob->id;
        $driveStore->fakeDriveVersionsService->blobStatesByVersionId[701] = DriveBlob::STATE_PENDING;
        $downloadedFile = $this->buildFile('.agent/web/example.org/logo.png', 31, 701, (int)$downloadedBlob->id, '', 4);
        $downloadedFile->sha256 = null;
        $driveStore->fakeDriveWorkingCopiesService->changePagesByWorkingCopyId[$workingCopyId][] = $this->buildChanges($toCursor, $downloadedFile);
        return $downloadedBlob;
    }

    public function testACallRecordsItsChangesAndTheFlushSavesThemIntoTheWorkingCopy(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sha256 = hash('sha256', 'a;b');
        $statusChange = ['path' => 'out/report.csv', 'kind' => 'added', 'sha256' => $sha256, 'size' => 3, 'type' => 'file'];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['status'] = [['changes' => [$statusChange]]];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['stage'] = [['changes' => [$statusChange]]];
        $driveStore->fakeDriveRunnerClientService->driveAnswersByCall['upload'] = [['uploads' => [['sha256' => $sha256, 'ok' => true]]]];
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));

        $sandboxFileWrite = $sandboxWorkspacesService->writeWorkspaceFileBytes('space-3', 'out/report.csv', 'a;b', 'conversation-5');

        self::assertSame(SandboxWorkspaceSyncResult::CHANGE_NEW, $sandboxFileWrite->syncResult->changes[0]->change);
        self::assertSame('uncommitted, saved to the drive at turn end', $sandboxFileWrite->syncResult->changes[0]->expiryLabel);
        self::assertSame(['space-3'], $sandboxWorkspacesService->startedFlushProcesses);
        self::assertSame([], $driveStore->fakeDriveWorkingCopiesService->stagedChangeCalls, 'nothing staged before the flush');

        $sandboxWorkspacesService->flushPendingChanges('space-3');

        $stagedChange = $driveStore->fakeDriveWorkingCopiesService->stagedChangeCalls[0]->first();
        self::assertSame('out/report.csv', $stagedChange->path);
        self::assertSame('5', $stagedChange->conversationKey, 'the conversation the change is committed with');
        $uploadBody = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('upload')[0];
        self::assertSame($sha256, $uploadBody['uploads'][0]['sha256']);
        self::assertStringEndsWith('/drive-content/workingCopies/blobs/' . $driveStore->fakeDriveBlobsService->completedBlobIds[0] . '/content', $uploadBody['uploads'][0]['url']);
        self::assertStringStartsWith('wc-token-', (string)((array)$uploadBody['uploads'][0]['headers'])['X-Drive-Token']);
        self::assertArrayNotHasKey('driveBlobId', $uploadBody['uploads'][0], 'blob ids stay with PHP');
        self::assertNull($driveStore->fakeDriveWorkingCopiesService->completedPartListsByBlobId[$driveStore->fakeDriveBlobsService->completedBlobIds[0]], 'one PUT: I18 without a part list');
        $stagedBlobId = $driveStore->fakeDriveBlobsService->completedBlobIds[0];
        self::assertSame(DriveBlob::STATE_STAGED, $driveStore->fakeDriveBlobsService->blobsById[$stagedBlobId]->state);
        self::assertNull($sandboxWorkspacesService->findDirtyMark('space-3'));

        $sandboxWorkspacesService->flushPendingChanges('space-3');
        self::assertCount(1, $driveStore->fakeDriveWorkingCopiesService->stagedChangeCalls, 'a change saved before is not staged again');
    }

    public function testTheTurnEndCommitsTheConversationAndAConflictComesBackAsANoteOnce(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = $this->buildFiles($this->buildFile('out/a.txt', 24, 700, null, hash('sha256', 'a'), 1));
        $conflictedFile = $this->buildFile('NOTES.md', 21, 701, null, hash('sha256', 'mine'), 4);
        $conflictedFile->conflictReason = 'changed in the drive meanwhile';
        $driveCommitResult->conflictedFiles = $this->buildFiles($conflictedFile);
        $driveStore->fakeDriveWorkingCopiesService->nextCommitResult = $driveCommitResult;

        $summaryLine = $sandboxWorkspacesService->commitAtTurnEnd('space-3', 'conversation-5', 0);

        self::assertNotNull($summaryLine);
        self::assertSame('5', $driveStore->fakeDriveWorkingCopiesService->commitCalls[0]['conversationKey'], 'only the conversation\'s changes');
        // the drive's after-commit hook (SandboxDriveWorkingCopyListener) moves the runner's base
        $sandboxSession = $sandboxWorkspacesService->findSession('space-3');
        $driveStore->applyCommitToRunner($sandboxSession, $driveStore->findSessionState($sandboxSession), $driveStore->getWorkingCopyOfKey('space-3'), $driveCommitResult, null);
        $runnerCommit = $driveStore->fakeDriveRunnerClientService->findDriveCallBodies('commit')[0];
        self::assertSame('out/a.txt', $runnerCommit['committed'][0]['path']);
        self::assertSame('NOTES.md', $runnerCommit['conflicts'][0]['path']);
        $pendingNotes = $sandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5');
        self::assertCount(1, $pendingNotes);
        self::assertStringContainsString('conflict: NOTES.md', $pendingNotes[0]);
        self::assertSame([], $sandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5'), 'a note is given once');
    }

    public function testTheTurnEndCommitReportsItsCommittedResultsOfOutAsDriveReferences(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $removedResult = $this->buildFile('out/old.csv', 26, 703, null, hash('sha256', 'old'), 3);
        $removedResult->isRemoved = true;
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = $this->buildFiles(
            $this->buildFile('out/cards/animals.pdf', 24, 700, null, hash('sha256', 'a'), 1),
            $this->buildFile('work/5/make.py', 25, 701, null, hash('sha256', 'b'), 1),
            $this->buildFile('NOTES.md', 27, 704, null, hash('sha256', 'n'), 1),
            $removedResult,
            $this->buildFile('out/cards/animals.png', 28, 705, null, hash('sha256', 'c'), 1)
        );
        $driveStore->fakeDriveWorkingCopiesService->nextCommitResult = $driveCommitResult;

        $sandboxTurnEndCommit = $sandboxWorkspacesService->commitAtTurnEndReportingResultFiles('space-3', 'conversation-5', 0);

        self::assertNotNull($sandboxTurnEndCommit->summaryLine);
        self::assertSame(['drive/24', 'drive/28'], $sandboxTurnEndCommit->resultFileReferences, 'only files of out/ that still exist, in commit order');
        self::assertSame(CloudDriveAgentDriveStoreService::STORE_NAME, $sandboxTurnEndCommit->fileStoreName);
        self::assertTrue($sandboxTurnEndCommit->hasResultFiles());
    }

    public function testATurnEndCommitWithoutResultsOfOutReportsNoFiles(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = $this->buildFiles($this->buildFile('lib/tool.py', 30, 710, null, hash('sha256', 't'), 1));
        $driveStore->fakeDriveWorkingCopiesService->nextCommitResult = $driveCommitResult;

        $sandboxTurnEndCommit = $sandboxWorkspacesService->commitAtTurnEndReportingResultFiles('space-3', 'conversation-5', 0);

        self::assertNotNull($sandboxTurnEndCommit->summaryLine);
        self::assertSame([], $sandboxTurnEndCommit->resultFileReferences);
        self::assertFalse($sandboxTurnEndCommit->hasResultFiles());
    }

    public function testAFailedTurnEndCommitNeverFailsTheTurnAndLeavesANote(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $driveStore->fakeDriveWorkingCopiesService->nextCommitException = new RuntimeException('database gone');

        self::assertNull($sandboxWorkspacesService->commitAtTurnEnd('space-3', 'conversation-5', 0));

        self::assertStringContainsString('database gone', $driveStore->loggedErrors[0]);
        self::assertStringContainsString('the save at the end of the last turn failed', $sandboxWorkspacesService->takePendingNotes('space-3', 'conversation-5')[0]);
    }

    public function testTheDriveCliPauseIsAnsweredAndContinued(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setUploadInBackground(true);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $driveStore->fakeDriveRunnerClientService->pausedExecAnswer = [
            'status' => 'DRIVE_REQUESTS',
            'seq' => 4,
            'driveRequests' => [
                ['requestId' => 'r1', 'verb' => 'pull', 'payload' => []],
                ['requestId' => 'r2', 'verb' => 'share', 'payload' => []],
            ],
        ];

        $sandboxCommandRun = $sandboxWorkspacesService->runShellCommand('space-3', 'conversation-5', 'drive pull', 30, false);

        self::assertSame('OK', $sandboxCommandRun->execAnswer['status']);
        $responses = $driveStore->fakeDriveRunnerClientService->continuedResponses[0];
        self::assertTrue($responses[0]['ok']);
        self::assertSame('already up to date', $responses[0]['message']);
        self::assertFalse($responses[1]['ok']);
        self::assertSame('drive share is not known to the agent host', $responses[1]['message']);
    }

    public function testACommitTheDriveStoredButTheSandboxNeverConfirmedSaysExactlyThat(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setUploadInBackground(true);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = $this->buildFiles($this->buildFile('out/a.txt', 24, 700, null, hash('sha256', 'a'), 1));
        $driveStore->fakeDriveWorkingCopiesService->nextCommitResult = $driveCommitResult;
        $driveStore->fakeDriveRunnerClientService->pausedExecAnswer = [
            'status' => 'DRIVE_REQUESTS',
            'execId' => 'x_4',
            'driveRequests' => [['requestId' => 'r1', 'verb' => 'commit', 'payload' => ['message' => 'save', 'changes' => [['path' => 'out/a.txt']]]]],
        ];
        $driveStore->fakeDriveRunnerClientService->continueFailure = SandboxRunnerException::fromRunner(0, SandboxRunnerException::NO_ANSWER, 'the sandbox did not confirm the answers');

        try {
            $sandboxWorkspacesService->runShellCommand('space-3', 'conversation-5', 'drive commit -m save', 30, false);
            self::fail('no exception');
        } catch (SandboxRunnerException $sandboxRunnerException) {
            self::assertSame(SandboxRunnerException::NO_ANSWER, $sandboxRunnerException->runnerErrorCode, 'never repeated');
            self::assertStringContainsString('the commit IS stored in the drive, but the sandbox did not confirm it', $sandboxRunnerException->getMessage());
        }
        self::assertCount(1, $driveStore->fakeDriveWorkingCopiesService->commitCalls, 'committed once');
    }

    public function testMountModesInTheClaimAreTheModesTheDriveToolsApply(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        // a space people outside the staff see, mounted read_write: the tools write it only with consent
        $sharedSpace = new DriveSpace();
        $sharedSpace->id = 60;
        $sharedSpace->spaceKind = 'world';
        $sharedSpace->title = 'World files';
        $sharedSpace->audience = DriveSpace::AUDIENCE_SHARED;
        $driveStore->fakeDriveSpacesService->spacesById[60] = $sharedSpace;
        $sharedMount = new DriveSpaceMount();
        $sharedMount->driveSpace = $sharedSpace;
        $sharedMount->mountName = 'world';
        $sharedMount->mode = AgentDriveMount::MODE_READ_WRITE;
        $driveStore->fakeDriveSpaceMountResolverService->driveSpaceMounts->add($sharedMount);
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));

        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        $mountModes = array_column($driveStore->fakeDriveRunnerClientService->driveClaimBlocks[0]['mounts'], 'mode', 'name');
        self::assertSame(AgentDriveMount::MODE_WRITE_WITH_CONSENT, $mountModes['world'], 'drive status shows what the tools allow, not the raw mode');
        self::assertSame(AgentDriveMount::MODE_READ_ONLY, $mountModes['library']);
    }

    public function testAPinIntoAMountReadsTheSpaceOfTheRequestWhenItsItemsNameNone(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $driveStore->fakeDriveChangesService->newestChangeIdsBySpaceId = [7 => 40, 50 => 12];
        $driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($driveStore->fakeDriveSpacesService->spacesById[7], 'space-3');
        $driveStore->fakeDriveWorkingCopiesService->findOrCreateWorkingCopy($driveStore->fakeDriveSpacesService->spacesById[50], 'space-3~library');
        $reportBlob = $driveStore->fakeDriveBlobsService->addBlob(50, hash('sha256', 'report'), 6);
        $reportVersion = $driveStore->fakeDriveVersionsService->addVersion(402, 'report');
        $reportVersion->driveSpaceId = 50;
        $reportVersion->driveBlobId = (int)$reportBlob->id;
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setUploadInBackground(true);
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        // the runner's `drive pin drivespaces/library/reports`: the space once on the request, not on its items
        $driveStore->fakeDriveRunnerClientService->pausedExecAnswer = [
            'status' => 'DRIVE_REQUESTS',
            'seq' => 4,
            'driveRequests' => [[
                'requestId' => 'r1',
                'verb' => 'pin',
                'payload' => [
                    'folder' => 'drivespaces/library/reports',
                    'space' => 'library',
                    'spaceId' => 50,
                    'items' => [['path' => 'drivespaces/library/reports/q3.md', 'nodeId' => 32, 'versionId' => 402, 'sha256' => hash('sha256', 'report'), 'size' => 6]],
                ],
            ]],
        ];

        $sandboxWorkspacesService->runShellCommand('space-3', 'conversation-5', 'drive pin drivespaces/library/reports', 30, false);

        $response = $driveStore->fakeDriveRunnerClientService->continuedResponses[0][0];
        self::assertTrue($response['ok'], (string)($response['message'] ?? ''));
        self::assertStringNotContainsString('is not mounted', (string)($response['message'] ?? ''));
    }

    public function testFilesTheCommandNamedThatAreNotLocalGetAHint(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        self::assertSame([], $driveStore->buildCommandHintLines(['exitCode' => 0]));
        $hintLines = $driveStore->buildCommandHintLines(['notLocal' => [['path' => 'data/big.csv', 'size' => 30000000]], 'notLocalBytes' => 30000000]);
        self::assertStringContainsString('1 file(s) the command named are not local', $hintLines[0]);
        self::assertStringContainsString('drive get data/big.csv', $hintLines[2]);
    }

    public function testAReleaseCommitsWhatIsLeftAndTheResetDropsTheSavedChanges(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('space-3', 'conversation-5', 'turn-1', 3));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $driveCommitResult = new DriveCommitResult();
        $driveCommitResult->committedFiles = $this->buildFiles($this->buildFile('out/a.txt', 24, 700, null, hash('sha256', 'a'), 1));
        $driveStore->fakeDriveWorkingCopiesService->nextCommitResult = $driveCommitResult;

        self::assertTrue($sandboxWorkspacesService->releaseSession('space-3'));

        self::assertSame(1, $sandboxWorkspacesService->lastReleaseCommittedChangeCount);
        self::assertNull($driveStore->fakeDriveWorkingCopiesService->commitCalls[0]['conversationKey'], 'every conversation\'s changes');
        self::assertNull($sandboxWorkspacesService->findSession('space-3'));

        $ownWorkingCopy = $driveStore->getWorkingCopyOfKey('space-3');
        $savedEntry = new DriveWorkingCopyEntry();
        $savedEntry->path = 'x.txt';
        $driveStore->fakeDriveWorkingCopiesService->entriesByWorkingCopyId[(int)$ownWorkingCopy->id]['x.txt'] = $savedEntry;
        $sandboxWorkspacesService->resetSession('space-3');
        self::assertSame(1, $sandboxWorkspacesService->lastResetDiscardedChangeCount);
        self::assertSame([], $driveStore->fakeDriveWorkingCopiesService->entriesByWorkingCopyId[(int)$ownWorkingCopy->id]);
    }

    protected function buildCallContext(string $workspaceKey, string $conversationKey, ?string $turnKey, ?int $agentSpaceId): SandboxCallContext
    {
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = $workspaceKey;
        $sandboxCallContext->conversationKey = $conversationKey;
        $sandboxCallContext->turnKey = $turnKey;
        $sandboxCallContext->agentSpaceId = $agentSpaceId;
        return $sandboxCallContext;
    }

    protected function buildFile(string $path, int $driveNodeId, int $versionId, ?int $driveBlobId, string $sha256, int $sizeBytes): DriveWorkingCopyFile
    {
        $driveWorkingCopyFile = new DriveWorkingCopyFile();
        $driveWorkingCopyFile->path = $path;
        $driveWorkingCopyFile->driveNodeId = $driveNodeId;
        $driveWorkingCopyFile->versionId = $versionId;
        $driveWorkingCopyFile->versionNumber = 1;
        $driveWorkingCopyFile->driveBlobId = $driveBlobId;
        $driveWorkingCopyFile->sha256 = $sha256;
        $driveWorkingCopyFile->sizeBytes = $sizeBytes;
        return $driveWorkingCopyFile;
    }

    protected function buildFiles(DriveWorkingCopyFile ...$driveWorkingCopyFiles): DriveWorkingCopyFiles
    {
        $files = new DriveWorkingCopyFiles();
        foreach ($driveWorkingCopyFiles as $driveWorkingCopyFile) {
            $files->add($driveWorkingCopyFile);
        }
        return $files;
    }

    protected function buildChanges(int $toCursor, DriveWorkingCopyFile ...$driveWorkingCopyFiles): DriveWorkingCopyChanges
    {
        $driveWorkingCopyChanges = new DriveWorkingCopyChanges();
        $driveWorkingCopyChanges->toCursor = $toCursor;
        $driveWorkingCopyChanges->changedFiles = $this->buildFiles(...$driveWorkingCopyFiles);
        return $driveWorkingCopyChanges;
    }
}
