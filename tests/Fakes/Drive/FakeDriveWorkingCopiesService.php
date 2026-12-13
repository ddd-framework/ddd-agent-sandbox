<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\Blobs\DriveBlob;
use DDD\Domain\CloudDrive\Entities\Content\DriveRestoreGrant;
use DDD\Domain\CloudDrive\Entities\Nodes\DriveNode;
use DDD\Domain\CloudDrive\Entities\Spaces\DriveSpace;
use DDD\Domain\CloudDrive\Entities\Uploads\DriveStagedBlobUpload;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResolutions;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveStagedChanges;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveStagedUpload;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveStagedUploads;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopy;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyChanges;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyEntries;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyEntry;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFiles;
use DDD\Domain\CloudDrive\Services\DriveWorkingCopiesService;
use DDD\Domain\CloudDrive\Exceptions\DriveServiceConflictException;
use DDD\Infrastructure\ObjectStorage\ObjectStorageUploadedParts;
use DDD\Infrastructure\Exceptions\BadRequestException;
use RuntimeException;

/**
 * Working copies in memory: base maps, saved entries, pages of changes, pull marks, staging (each new content gets a
 * blob of {@see FakeDriveBlobsService} and its staged-blob upload with a working-copy token) and a scripted commit result.
 */
class FakeDriveWorkingCopiesService extends DriveWorkingCopiesService
{
    /** @var DriveWorkingCopy[] by id */
    public array $workingCopiesById = [];

    /** @var DriveWorkingCopyFiles[] the base map by working copy id */
    public array $baseMapsByWorkingCopyId = [];

    /** @var DriveWorkingCopyEntry[][] saved entries by working copy id, by path */
    public array $entriesByWorkingCopyId = [];

    /** @var DriveWorkingCopyChanges[][] the pages findChangesSince() answers, by working copy id (shifted) */
    public array $changePagesByWorkingCopyId = [];

    /** @var bool[] pull marks by working copy id */
    public array $pullMarksByWorkingCopyId = [];

    /** @var DriveStagedChanges[] every stageChanges() call */
    public array $stagedChangeCalls = [];

    /** @var array<int, array{paths: string[]|null, conversationKey: string|null, message: string}> every commit */
    public array $commitCalls = [];

    public ?DriveCommitResult $nextCommitResult = null;

    public ?RuntimeException $nextCommitException = null;

    public FakeDriveBlobsService $fakeDriveBlobsService;

    protected int $nextWorkingCopyId = 100;

    public function __construct(FakeDriveBlobsService $fakeDriveBlobsService)
    {
        $this->fakeDriveBlobsService = $fakeDriveBlobsService;
    }

    /** @var array<int, ObjectStorageUploadedParts|null> the parts of completeStagedBlob(), by blob id */
    public array $completedPartListsByBlobId = [];

    /** @var array<int, string> the bytes readRestoreBlob() answers, by blob id */
    public array $restoreBytesByBlobId = [];

    /** @var int the part size of a staged blob; 0: every blob is one PUT */
    public int $partSizeBytes = 0;

    /** @var string[] paths whose staging the service refuses with 409 (target folder trashed or transfer-locked) */
    public array $conflictPaths = [];

    /** @var int[] blob ids whose completion (I18) fails */
    public array $failingCompletionBlobIds = [];

    public function find(string|int|null $entityId, bool $useEntityRegistrCache = true): ?DriveWorkingCopy
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->workingCopiesById[(int)$entityId] ?? null;
    }

    public function findOrCreateWorkingCopy(DriveSpace $driveSpace, string $workingCopyKey): DriveWorkingCopy
    {
        FakeDriveCallLog::record(__METHOD__);
        $driveWorkingCopy = $this->findWorkingCopy($driveSpace, $workingCopyKey);
        if ($driveWorkingCopy !== null) {
            return $driveWorkingCopy;
        }
        $driveWorkingCopy = new DriveWorkingCopy();
        $driveWorkingCopy->id = $this->nextWorkingCopyId++;
        $driveWorkingCopy->driveSpaceId = (int)$driveSpace->id;
        $driveWorkingCopy->workingCopyKey = $workingCopyKey;
        $driveWorkingCopy->changeCursor = 0;
        $this->workingCopiesById[(int)$driveWorkingCopy->id] = $driveWorkingCopy;
        return $driveWorkingCopy;
    }

    public function findWorkingCopy(DriveSpace $driveSpace, string $workingCopyKey): ?DriveWorkingCopy
    {
        FakeDriveCallLog::record(__METHOD__);
        foreach ($this->workingCopiesById as $driveWorkingCopy) {
            if ($driveWorkingCopy->driveSpaceId === (int)$driveSpace->id && $driveWorkingCopy->workingCopyKey === $workingCopyKey) {
                return $driveWorkingCopy;
            }
        }
        return null;
    }

    public function buildBaseMap(DriveWorkingCopy $driveWorkingCopy): DriveWorkingCopyFiles
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->baseMapsByWorkingCopyId[(int)$driveWorkingCopy->id] ?? new DriveWorkingCopyFiles();
    }

    public function stageChanges(DriveWorkingCopy $driveWorkingCopy, DriveStagedChanges $driveStagedChanges): DriveStagedUploads
    {
        FakeDriveCallLog::record(__METHOD__);
        if ($driveStagedChanges->count() > self::MAX_STAGED_CHANGES) {
            throw new BadRequestException(sprintf('At most %d changes are saved per call.', self::MAX_STAGED_CHANGES));
        }
        foreach ($driveStagedChanges->getElements() as $driveStagedChange) {
            if (in_array($driveStagedChange->path, $this->conflictPaths, true)) {
                throw DriveServiceConflictException::fromServiceAnswer(409, 'The target folder of ' . $driveStagedChange->path . ' is in the trash.', 'FOLDER_TRASHED');
            }
        }
        $this->stagedChangeCalls[] = $driveStagedChanges;
        $driveStagedUploads = new DriveStagedUploads();
        foreach ($driveStagedChanges->getElements() as $driveStagedChange) {
            $driveWorkingCopyEntry = new DriveWorkingCopyEntry();
            $driveWorkingCopyEntry->driveWorkingCopyId = (int)$driveWorkingCopy->id;
            $driveWorkingCopyEntry->path = $driveStagedChange->path;
            $driveWorkingCopyEntry->changeKind = $driveStagedChange->changeKind;
            $driveWorkingCopyEntry->conversationKey = $driveStagedChange->conversationKey;
            $driveStagedUpload = new DriveStagedUpload();
            $driveStagedUpload->path = $driveStagedChange->path;
            if ($driveStagedChange->sha256 !== null) {
                $driveBlob = $this->fakeDriveBlobsService->addUploadingBlob((int)$driveWorkingCopy->driveSpaceId, $driveStagedChange->sha256, $driveStagedChange->sizeBytes);
                $driveWorkingCopyEntry->stagedDriveBlobId = (int)$driveBlob->id;
                $driveStagedBlobUpload = new DriveStagedBlobUpload();
                $driveStagedBlobUpload->driveBlobId = (int)$driveBlob->id;
                $driveStagedBlobUpload->sizeBytes = (int)$driveStagedChange->sizeBytes;
                $driveStagedBlobUpload->contentUrl = 'http://drive.test/drive-content/workingCopies/blobs/' . $driveBlob->id . '/content';
                $driveStagedBlobUpload->partUrlPrefix = 'http://drive.test/drive-content/workingCopies/blobs/' . $driveBlob->id . '/parts';
                $driveStagedBlobUpload->completeUrl = 'http://drive.test/drive-content/workingCopies/blobs/' . $driveBlob->id . '/complete';
                // one token per blob (server f5be392: payload `b` = driveBlobId)
                $driveStagedBlobUpload->workingCopyToken = 'wc-token-' . $driveWorkingCopy->id . '-blob-' . $driveBlob->id;
                if ($this->partSizeBytes > 0 && $driveStagedBlobUpload->sizeBytes > $this->partSizeBytes) {
                    $driveStagedBlobUpload->isMultipart = true;
                    $driveStagedBlobUpload->partSizeBytes = $this->partSizeBytes;
                    $driveStagedBlobUpload->partCount = (int)ceil($driveStagedBlobUpload->sizeBytes / $this->partSizeBytes);
                }
                $driveStagedUpload->stagedBlob = $driveStagedBlobUpload;
            }
            $this->entriesByWorkingCopyId[(int)$driveWorkingCopy->id][$driveStagedChange->path] = $driveWorkingCopyEntry;
            $driveStagedUploads->add($driveStagedUpload);
        }
        return $driveStagedUploads;
    }

    public function discardChanges(DriveWorkingCopy $driveWorkingCopy, array $paths): void
    {
        FakeDriveCallLog::record(__METHOD__);
        foreach ($paths as $path) {
            unset($this->entriesByWorkingCopyId[(int)$driveWorkingCopy->id][$path]);
        }
    }

    public function commitChanges(
        DriveWorkingCopy $driveWorkingCopy,
        string $message,
        ?array $paths = null,
        ?DriveCommitResolutions $driveCommitResolutions = null,
        ?string $conversationKey = null,
        string $origin = DriveNode::ORIGIN_AGENT
    ): DriveCommitResult {
        FakeDriveCallLog::record(__METHOD__);
        $this->commitCalls[] = ['paths' => $paths, 'conversationKey' => $conversationKey, 'message' => $message];
        if ($this->nextCommitException !== null) {
            throw $this->nextCommitException;
        }
        $driveCommitResult = $this->nextCommitResult ?? new DriveCommitResult();
        $driveCommitResult->committedFiles ??= new DriveWorkingCopyFiles();
        $driveCommitResult->conflictedFiles ??= new DriveWorkingCopyFiles();
        return $driveCommitResult;
    }

    public function findChangesSince(DriveWorkingCopy $driveWorkingCopy, ?int $afterChangeId = null, int $limit = self::MAX_CHANGES_PER_PAGE): DriveWorkingCopyChanges
    {
        FakeDriveCallLog::record(__METHOD__);
        $pages = $this->changePagesByWorkingCopyId[(int)$driveWorkingCopy->id] ?? [];
        if ($pages === []) {
            $driveWorkingCopyChanges = new DriveWorkingCopyChanges();
            $driveWorkingCopyChanges->fromCursor = (int)$driveWorkingCopy->changeCursor;
            $driveWorkingCopyChanges->toCursor = (int)$driveWorkingCopy->changeCursor;
            $driveWorkingCopyChanges->changedFiles = new DriveWorkingCopyFiles();
            return $driveWorkingCopyChanges;
        }
        return array_shift($this->changePagesByWorkingCopyId[(int)$driveWorkingCopy->id]);
    }

    public function requestPull(DriveWorkingCopy $driveWorkingCopy): void
    {
        FakeDriveCallLog::record(__METHOD__);
        $this->pullMarksByWorkingCopyId[(int)$driveWorkingCopy->id] = true;
    }

    public function isPullRequested(DriveWorkingCopy $driveWorkingCopy): bool
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->pullMarksByWorkingCopyId[(int)$driveWorkingCopy->id] ?? false;
    }

    public function consumePullRequest(DriveWorkingCopy $driveWorkingCopy): bool
    {
        FakeDriveCallLog::record(__METHOD__);
        $isPullRequested = $this->isPullRequested($driveWorkingCopy);
        unset($this->pullMarksByWorkingCopyId[(int)$driveWorkingCopy->id]);
        return $isPullRequested;
    }

    public function acknowledgeChanges(DriveWorkingCopy $driveWorkingCopy, int $toCursor): void
    {
        FakeDriveCallLog::record(__METHOD__);
        if ($toCursor > (int)$driveWorkingCopy->changeCursor) {
            $driveWorkingCopy->changeCursor = $toCursor;
        }
    }

    public function findEntries(DriveWorkingCopy $driveWorkingCopy): DriveWorkingCopyEntries
    {
        FakeDriveCallLog::record(__METHOD__);
        $driveWorkingCopyEntries = new DriveWorkingCopyEntries();
        foreach ($this->entriesByWorkingCopyId[(int)$driveWorkingCopy->id] ?? [] as $driveWorkingCopyEntry) {
            $driveWorkingCopyEntries->add($driveWorkingCopyEntry);
        }
        return $driveWorkingCopyEntries;
    }

    public function findEntryByPath(DriveWorkingCopy $driveWorkingCopy, string $path): ?DriveWorkingCopyEntry
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->entriesByWorkingCopyId[(int)$driveWorkingCopy->id][$path] ?? null;
    }

    public function completeStagedBlob(DriveStagedBlobUpload $driveStagedBlobUpload, ?ObjectStorageUploadedParts $uploadedParts = null): DriveBlob
    {
        FakeDriveCallLog::record(__METHOD__);
        if (in_array($driveStagedBlobUpload->driveBlobId, $this->failingCompletionBlobIds, true)) {
            throw DriveServiceConflictException::fromServiceAnswer(409, 'The staged blob ' . $driveStagedBlobUpload->driveBlobId . ' is not complete.', 'BLOB_INCOMPLETE');
        }
        $this->completedPartListsByBlobId[$driveStagedBlobUpload->driveBlobId] = $uploadedParts;
        return $this->fakeDriveBlobsService->completeBlobAsStaged($driveStagedBlobUpload->driveBlobId);
    }

    public function readRestoreBlob(DriveRestoreGrant $driveRestoreGrant, ?int $maxBytes = null): string
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->restoreBytesByBlobId[$driveRestoreGrant->driveBlobId] ?? '';
    }

    public function isExcludedPath(string $path): bool
    {
        return str_starts_with($path, '.runner/');
    }
}
