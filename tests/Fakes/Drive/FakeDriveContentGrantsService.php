<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\Content\DriveRestoreGrant;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopy;
use DDD\Domain\CloudDrive\Services\DriveContentGrantsService;

/** Restore grants (I14) as URLs naming the blob, with a working-copy token per working copy */
class FakeDriveContentGrantsService extends DriveContentGrantsService
{
    public function __construct()
    {
    }

    public function createWorkspaceRestoreGrant(DriveWorkingCopy|int $driveWorkingCopy, int $driveBlobId, string $fileName): DriveRestoreGrant
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->buildRestoreGrant($driveWorkingCopy, $driveBlobId, $fileName);
    }

    public function buildRestoreGrant(DriveWorkingCopy|int $driveWorkingCopy, int $driveBlobId, string $fileName): DriveRestoreGrant
    {
        $driveWorkingCopyId = $driveWorkingCopy instanceof DriveWorkingCopy ? (int)$driveWorkingCopy->id : $driveWorkingCopy;
        $driveRestoreGrant = new DriveRestoreGrant();
        $driveRestoreGrant->driveBlobId = $driveBlobId;
        $driveRestoreGrant->fileName = $fileName;
        $driveRestoreGrant->url = 'https://proxy.test/restore/' . $driveBlobId . '/' . rawurlencode($fileName);
        $driveRestoreGrant->workingCopyToken = 'wc-token-' . $driveWorkingCopyId . '-blob-' . $driveBlobId;
        return $driveRestoreGrant;
    }
}
