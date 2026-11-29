<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The content facts of one drive version: its sha256 and size.
 *
 * @phpstan-consistent-constructor
 */
class SandboxDriveVersionFact extends ValueObject
{
    /** The drive file version. */
    public int $driveFileVersionId = 0;

    /** The lowercase sha256; null when the version names none. */
    public ?string $sha256 = null;

    /** The size in bytes; null when the version names none. */
    public ?int $size = null;

    /**
     * @param int $driveFileVersionId
     * @return string
     */
    public static function uniqueKeyForVersionId(int $driveFileVersionId): string
    {
        return self::uniqueKeyStatic($driveFileVersionId);
    }

    public function uniqueKey(): string
    {
        return static::uniqueKeyForVersionId($this->driveFileVersionId);
    }
}
