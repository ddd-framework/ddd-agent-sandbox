<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\Base\Entities\Entity;
use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersion;
use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersions;
use DDD\Domain\CloudDrive\Services\DriveVersionsService;

/** File versions in memory */
class FakeDriveVersionsService extends DriveVersionsService
{
    /** @var DriveFileVersion[] by id */
    public array $versionsById = [];

    public function __construct()
    {
    }

    public function find(string|int|null $entityId, bool $useEntityRegistrCache = true): ?Entity
    {
        return $this->versionsById[(int)$entityId] ?? null;
    }

    public function findVersionsByIds(array $driveFileVersionIds): DriveFileVersions
    {
        $driveFileVersions = new DriveFileVersions();
        foreach ($driveFileVersionIds as $driveFileVersionId) {
            if (isset($this->versionsById[(int)$driveFileVersionId])) {
                $driveFileVersions->add($this->versionsById[(int)$driveFileVersionId]);
            }
        }
        return $driveFileVersions;
    }

    /**
     * A version with the facts a comparison needs.
     */
    public function addVersion(int $driveFileVersionId, string $content): DriveFileVersion
    {
        $driveFileVersion = new DriveFileVersion();
        $driveFileVersion->id = $driveFileVersionId;
        $driveFileVersion->sha256 = hash('sha256', $content);
        $driveFileVersion->sizeBytes = strlen($content);
        $this->versionsById[$driveFileVersionId] = $driveFileVersion;
        return $driveFileVersion;
    }
}
