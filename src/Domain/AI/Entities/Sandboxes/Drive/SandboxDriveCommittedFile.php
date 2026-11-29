<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ValueObject;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveWorkingCopyFile;

/**
 * A file committed while a call that records its file changes runs, with the state of its path seen before the commit.
 *
 * @phpstan-consistent-constructor
 */
class SandboxDriveCommittedFile extends ValueObject
{
    /** The committed file. */
    public DriveWorkingCopyFile $file;

    /** The path as the last call saw it; null when it was not seen. */
    public ?SandboxDriveSeenEntry $seenEntry = null;

    /**
     * @param DriveWorkingCopyFile $driveWorkingCopyFile
     * @param SandboxDriveSeenEntry|null $sandboxDriveSeenEntry
     * @return static
     */
    public static function of(DriveWorkingCopyFile $driveWorkingCopyFile, ?SandboxDriveSeenEntry $sandboxDriveSeenEntry): static
    {
        $sandboxDriveCommittedFile = new static();
        $sandboxDriveCommittedFile->file = $driveWorkingCopyFile;
        $sandboxDriveCommittedFile->seenEntry = $sandboxDriveSeenEntry;
        return $sandboxDriveCommittedFile;
    }
}
