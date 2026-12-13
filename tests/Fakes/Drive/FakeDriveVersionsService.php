<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersion;
use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersions;
use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersionState;
use DDD\Domain\CloudDrive\Entities\Versions\DriveFileVersionStates;
use DDD\Domain\CloudDrive\Services\DriveVersionsService;

/** File versions in memory */
class FakeDriveVersionsService extends DriveVersionsService
{
    /** @var DriveFileVersion[] by id */
    public array $versionsById = [];

    public function __construct()
    {
    }

    /** @var string[] the blob state findVersionStates() answers, by version id (unknown versions are left out) */
    public array $blobStatesByVersionId = [];

    /** @var int[] every version whose state was asked (D5), in order */
    public array $stateLookups = [];

    public function find(string|int|null $entityId, bool $useEntityRegistrCache = true): ?DriveFileVersion
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->versionsById[(int)$entityId] ?? null;
    }

    public function findVersionStates(array $driveFileVersionIds, ?int $driveSpaceId = null): DriveFileVersionStates
    {
        FakeDriveCallLog::record(__METHOD__);
        $driveFileVersionStates = new DriveFileVersionStates();
        foreach ($driveFileVersionIds as $driveFileVersionId) {
            $this->stateLookups[] = (int)$driveFileVersionId;
            if (!isset($this->blobStatesByVersionId[(int)$driveFileVersionId])) {
                continue;
            }
            $driveFileVersionState = new DriveFileVersionState();
            $driveFileVersionState->driveFileVersion = $this->versionsById[(int)$driveFileVersionId] ?? new DriveFileVersion();
            $driveFileVersionState->driveFileVersion->id ??= (int)$driveFileVersionId;
            $driveFileVersionState->blobState = $this->blobStatesByVersionId[(int)$driveFileVersionId];
            $driveFileVersionStates->add($driveFileVersionState);
        }
        return $driveFileVersionStates;
    }

    public function findVersionsByIds(array $driveFileVersionIds, ?int $driveSpaceId = null): DriveFileVersions
    {
        FakeDriveCallLog::record(__METHOD__);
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
