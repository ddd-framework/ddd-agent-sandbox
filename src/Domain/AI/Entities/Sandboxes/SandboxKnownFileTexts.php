<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The texts the current call holds itself for a file it writes: the content it read before its write and the
 * content it wrote. The typed change of the file takes them instead of reading the runner again.
 *
 * @phpstan-consistent-constructor
 */
class SandboxKnownFileTexts extends ValueObject
{
    /** The content before the write; null when the call does not hold it. */
    public ?string $textBefore = null;

    /** The content the call wrote; null when the call does not hold it. */
    public ?string $textAfter = null;
}
