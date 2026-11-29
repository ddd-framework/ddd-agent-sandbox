<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\SandboxFolderKnownCheck;
use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\Base\Entities\ValueObject;
use DDD\Infrastructure\Cache\Cache;

/**
 * The folder check of a drive workspace for one call: a folder of the own drive was there before the call when a path
 * that was there lies below it, or the drive holds the folder. The drive is asked at most {@see $maxLookups} times (a
 * folder not asked for counts as known: no record); folders found are remembered in the session's cache.
 *
 * @phpstan-consistent-constructor
 */
class SandboxDriveFolderKnownCheck extends ValueObject implements SandboxFolderKnownCheck
{
    /** @var string[] Paths that were there before the call */
    public array $knownPaths = [];

    /** @var bool[] Folders known to be in the drive, by folder path */
    public array $knownFolders = [];

    /** The drive lookups made so far. */
    public int $lookupCount = 0;

    /** The most drive lookups of the call. */
    public int $maxLookups = 0;

    /** The most folders remembered in the cache. */
    public int $maxRememberedFolders = 0;

    /** The cache key of the remembered folders. */
    public string $foldersCacheKey = '';

    /** The own drive space of the workspace. */
    public int $driveSpaceId = 0;

    /** The account the drive is asked as. */
    public int $operatorAccountId = 0;

    /** The store that asks the drive; never serialised. */
    protected SandboxDriveWorkspaceStoreService $sandboxDriveWorkspaceStoreService;

    /** The cache the remembered folders live in; never serialised. */
    protected Cache $cache;

    /**
     * @param SandboxDriveWorkspaceStoreService $sandboxDriveWorkspaceStoreService
     * @param Cache $cache
     * @return static
     */
    public static function forStore(SandboxDriveWorkspaceStoreService $sandboxDriveWorkspaceStoreService, Cache $cache): static
    {
        $sandboxDriveFolderKnownCheck = new static();
        $sandboxDriveFolderKnownCheck->sandboxDriveWorkspaceStoreService = $sandboxDriveWorkspaceStoreService;
        $sandboxDriveFolderKnownCheck->cache = $cache;
        return $sandboxDriveFolderKnownCheck;
    }

    public function isFolderKnown(string $folderPath): bool
    {
        if (isset($this->knownFolders[$folderPath])) {
            return true;
        }
        foreach ($this->knownPaths as $knownPath) {
            if (str_starts_with((string)$knownPath, $folderPath . '/')) {
                return true;
            }
        }
        if ($this->lookupCount >= $this->maxLookups) {
            return true;
        }
        $this->lookupCount++;
        if (!$this->sandboxDriveWorkspaceStoreService->isFolderInDrive($this->driveSpaceId, $folderPath, $this->operatorAccountId)) {
            return false;
        }
        if (count($this->knownFolders) < $this->maxRememberedFolders) {
            $this->knownFolders[$folderPath] = true;
            $this->cache->set($this->foldersCacheKey, array_keys($this->knownFolders), SandboxWorkspacesService::SESSION_CACHE_SECONDS);
        }
        return true;
    }
}
