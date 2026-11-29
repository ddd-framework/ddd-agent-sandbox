<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The content facts of drive versions ({@see SandboxDriveVersionFact}), one per version.
 *
 * @property SandboxDriveVersionFact[] $elements
 * @method SandboxDriveVersionFact|null first()
 * @method SandboxDriveVersionFact|null getByUniqueKey(string $uniqueKey)
 * @method SandboxDriveVersionFact[] getElements()
 */
class SandboxDriveVersionFacts extends ObjectSet
{
    /**
     * @param int|null $driveFileVersionId
     * @return SandboxDriveVersionFact|null the facts of the version; null when they are unknown
     */
    public function findByVersionId(?int $driveFileVersionId): ?SandboxDriveVersionFact
    {
        if ($driveFileVersionId === null || $driveFileVersionId <= 0) {
            return null;
        }
        return $this->getByUniqueKey(SandboxDriveVersionFact::uniqueKeyForVersionId($driveFileVersionId));
    }
}
