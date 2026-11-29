<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The seen state of a drive workspace ({@see SandboxDriveSeenEntry}), one entry per path.
 *
 * @property SandboxDriveSeenEntry[] $elements
 * @method SandboxDriveSeenEntry|null first()
 * @method SandboxDriveSeenEntry|null getByUniqueKey(string $uniqueKey)
 * @method SandboxDriveSeenEntry[] getElements()
 */
class SandboxDriveSeenEntries extends ObjectSet
{
    /**
     * The seen state as the cache holds it, by path.
     *
     * @param mixed $cachedEntries
     * @return static
     */
    public static function fromCachedForm(mixed $cachedEntries): static
    {
        $sandboxDriveSeenEntries = new static();
        foreach (is_array($cachedEntries) ? $cachedEntries : [] as $path => $cachedEntry) {
            $sandboxDriveSeenEntry = SandboxDriveSeenEntry::fromCachedForm((string)$path, $cachedEntry);
            $sandboxDriveSeenEntries->add($sandboxDriveSeenEntry);
        }
        return $sandboxDriveSeenEntries;
    }

    /**
     * The records the cache keeps, by path (scalars only).
     *
     * @return array<string, array<string, string|int>>
     */
    public function toCachedForm(): array
    {
        $cachedEntries = [];
        foreach ($this->getElements() as $sandboxDriveSeenEntry) {
            $cachedEntries[$sandboxDriveSeenEntry->path] = $sandboxDriveSeenEntry->toCachedForm();
        }
        return $cachedEntries;
    }

    /**
     * @param string $path
     * @return SandboxDriveSeenEntry|null the entry of the path; null when the path was not seen
     */
    public function findByPath(string $path): ?SandboxDriveSeenEntry
    {
        return $this->getByUniqueKey(SandboxDriveSeenEntry::uniqueKeyForPath($path));
    }

    /**
     * @param string $path
     * @return bool whether the path was seen
     */
    public function hasPath(string $path): bool
    {
        return $this->findByPath($path) !== null;
    }

    /**
     * @param string $path
     * @return void
     */
    public function removePath(string $path): void
    {
        $sandboxDriveSeenEntry = $this->findByPath($path);
        if ($sandboxDriveSeenEntry !== null) {
            $this->remove($sandboxDriveSeenEntry);
        }
    }

    /**
     * @return string[] the paths seen
     */
    public function listPaths(): array
    {
        $paths = [];
        foreach ($this->getElements() as $sandboxDriveSeenEntry) {
            $paths[] = $sandboxDriveSeenEntry->path;
        }
        return $paths;
    }
}
