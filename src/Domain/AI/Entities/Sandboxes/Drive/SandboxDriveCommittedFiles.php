<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The files committed while one call that records its file changes runs ({@see SandboxDriveCommittedFile}), in commit
 * order.
 *
 * @property SandboxDriveCommittedFile[] $elements
 * @method SandboxDriveCommittedFile|null first()
 * @method SandboxDriveCommittedFile|null getByUniqueKey(string $uniqueKey)
 * @method SandboxDriveCommittedFile[] getElements()
 */
class SandboxDriveCommittedFiles extends ObjectSet
{
}
