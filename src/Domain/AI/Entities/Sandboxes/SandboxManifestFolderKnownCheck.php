<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The folder check of a manifest workspace: a folder was there before the call when the base manifest holds a file
 * below it.
 *
 * @phpstan-consistent-constructor
 */
class SandboxManifestFolderKnownCheck extends ValueObject implements SandboxFolderKnownCheck
{
    /** @var string[] The file paths of the base manifest */
    public array $basePaths = [];

    /**
     * @param string[] $basePaths
     * @return static
     */
    public static function ofBasePaths(array $basePaths): static
    {
        $sandboxManifestFolderKnownCheck = new static();
        $sandboxManifestFolderKnownCheck->basePaths = $basePaths;
        return $sandboxManifestFolderKnownCheck;
    }

    public function isFolderKnown(string $folderPath): bool
    {
        foreach ($this->basePaths as $basePath) {
            if (str_starts_with($basePath, $folderPath . '/')) {
                return true;
            }
        }
        return false;
    }
}
