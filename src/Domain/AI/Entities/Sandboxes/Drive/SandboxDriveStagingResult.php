<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ValueObject;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveStagedUpload;
use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveStagedUploads;

/**
 * What staging the changes of a save did (I8 in chunks): the staged uploads the service answered, each with its own
 * working-copy token, and the paths the service refused with their failure line
 */
class SandboxDriveStagingResult extends ValueObject
{
    public DriveStagedUploads $stagedUploads;

    /** @var array<string, string> The failure line of each refused path, by path */
    public array $failedLinesByPath = [];

    public function __construct()
    {
        $this->stagedUploads = new DriveStagedUploads();
        parent::__construct();
    }

    public function addStagedUpload(DriveStagedUpload $driveStagedUpload): void
    {
        $this->stagedUploads->add($driveStagedUpload);
    }

    public function addFailedPath(string $path, string $failureLine): void
    {
        $this->failedLinesByPath[$path] = $failureLine;
    }

    /** Takes over the uploads and failed paths of a part of the staging (a chunk, a path staged on its own) */
    public function addResult(SandboxDriveStagingResult $sandboxDriveStagingResult): void
    {
        foreach ($sandboxDriveStagingResult->stagedUploads->getElements() as $driveStagedUpload) {
            $this->addStagedUpload($driveStagedUpload);
        }
        $this->failedLinesByPath = $sandboxDriveStagingResult->failedLinesByPath + $this->failedLinesByPath;
    }
}
