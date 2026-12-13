<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\Spaces\DriveSpace;
use DDD\Domain\CloudDrive\Services\DriveSpacesService;

/** Spaces in memory; every right is held */
class FakeDriveSpacesService extends DriveSpacesService
{
    /** @var DriveSpace[] by id */
    public array $spacesById = [];

    public function __construct()
    {
    }

    /** @var DriveSpace[] by space key */
    public array $spacesByKey = [];

    public function find(string|int|null $entityId, bool $useEntityRegistrCache = true): ?DriveSpace
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->spacesById[(int)$entityId] ?? null;
    }

    /** @var \Throwable|null what the next K2 lookup throws */
    public ?\Throwable $nextFindSpaceByKeyException = null;

    public function findSpaceByKey(string $spaceKey): ?DriveSpace
    {
        FakeDriveCallLog::record(__METHOD__);
        if ($this->nextFindSpaceByKeyException !== null) {
            $exception = $this->nextFindSpaceByKeyException;
            $this->nextFindSpaceByKeyException = null;
            throw $exception;
        }
        return $this->spacesByKey[$spaceKey] ?? null;
    }

    public function findSpaceWithRight(int $driveSpaceId, string $right): ?DriveSpace
    {
        FakeDriveCallLog::record(__METHOD__);
        return $this->spacesById[$driveSpaceId] ?? null;
    }
}
