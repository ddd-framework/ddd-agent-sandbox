<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The Node projects of a project's image ({@see SandboxImageNodeProject}), one per image folder, in the order
 * image.yaml lists them.
 *
 * @property SandboxImageNodeProject[] $elements
 * @method SandboxImageNodeProject|null first()
 * @method SandboxImageNodeProject|null getByUniqueKey(string $uniqueKey)
 * @method SandboxImageNodeProject[] getElements()
 */
class SandboxImageNodeProjects extends ObjectSet
{
    public function findByTargetDirectory(string $targetDirectory): ?SandboxImageNodeProject
    {
        return $this->getByUniqueKey(SandboxImageNodeProject::uniqueKeyForTargetDirectory($targetDirectory));
    }
}
