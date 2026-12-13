<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\Content\DriveRestoreGrants;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopy;

/** Restore grants with I14B: one call grants many blobs (ddd-clouddrive 2.3+) */
class BatchGrantingFakeDriveContentGrantsService extends FakeDriveContentGrantsService
{
    /** @param int[] $driveBlobIds */
    public function createWorkspaceRestoreGrants(DriveWorkingCopy|int $driveWorkingCopy, array $driveBlobIds): DriveRestoreGrants
    {
        FakeDriveCallLog::record(__METHOD__);
        $driveRestoreGrants = new DriveRestoreGrants();
        foreach ($driveBlobIds as $driveBlobId) {
            $driveRestoreGrant = $this->buildRestoreGrant($driveWorkingCopy, (int)$driveBlobId, '');
            $driveRestoreGrants->add($driveRestoreGrant);
        }
        return $driveRestoreGrants;
    }
}
