<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;
use DDD\Infrastructure\Traits\Serializer\Attributes\HideProperty;
use DDD\Infrastructure\Validation\Constraints\Choice;

/**
 * One change of a workspace file: what the drive has not received yet (the drive status), or what one call changed
 * ({@see SandboxWorkspaceSyncResult::$driveChanges}). A change of a call also names the content before and after
 * (size, sha256), the mount the path lies in and, when the store read them, the two texts to compare.
 */
class SandboxDriveChange extends ValueObject
{
    public const string CHANGE_ADDED = 'ADDED';
    public const string CHANGE_MODIFIED = 'MODIFIED';
    public const string CHANGE_DELETED = 'DELETED';
    public const string CHANGE_RENAMED = 'RENAMED';
    /** A folder that is new to the drive with the first file a call put into it (never part of a drive status). */
    public const string CHANGE_DIRECTORY_CREATED = 'DIRECTORY_CREATED';

    public const array CHANGES = [self::CHANGE_ADDED, self::CHANGE_MODIFIED, self::CHANGE_DELETED, self::CHANGE_RENAMED, self::CHANGE_DIRECTORY_CREATED];

    /** The own drive of the workspace's space: /workspace is its working copy. */
    public const string MOUNT_KIND_OWN_DRIVE = 'OWN_DRIVE';

    /** A further drive space mounted below drivespaces/<mountName>/. */
    public const string MOUNT_KIND_SHARED_DRIVE = 'SHARED_DRIVE';

    /** A workspace of the manifest store: it belongs to no drive. */
    public const string MOUNT_KIND_SCRATCH = 'SCRATCH';

    /** The texts were not read: the time budget of the call was used up, the cap of compared files was reached, or the bytes are gone. */
    public const string DIFF_STATE_UNAVAILABLE = 'UNAVAILABLE';

    /** One side is larger than the text limit: not read. */
    public const string DIFF_STATE_TOO_LARGE = 'TOO_LARGE';

    /** One side is no text. */
    public const string DIFF_STATE_BINARY = 'BINARY';

    /** Nothing to compare (a folder, a rename without new content). */
    public const string DIFF_STATE_NONE = 'NONE';

    /** @var string The path relative to the workspace root */
    public string $path = '';

    /** @var string ADDED, MODIFIED, DELETED or RENAMED */
    #[Choice(choices: self::CHANGES)]
    public string $changeType = self::CHANGE_MODIFIED;

    /** @var string|null The former path of a renamed file */
    public ?string $previousPath = null;

    /** @var int|null The size of the changed file in bytes */
    public ?int $sizeBytes = null;

    /** @var int|null The size before the change in bytes; null for a new file or when unknown */
    public ?int $sizeBefore = null;

    /** @var string|null The sha256 of the content before the change */
    public ?string $sha256Before = null;

    /** @var string|null The sha256 of the content after the change; null for a deleted file */
    public ?string $sha256After = null;

    /** @var int|null The lines the change added, once it was compared */
    public ?int $linesAdded = null;

    /** @var int|null The lines the change removed, once it was compared */
    public ?int $linesRemoved = null;

    /** @var string|null One of the MOUNT_KIND_* constants */
    public ?string $mountKind = null;

    /** @var string|null The mount name of a path below drivespaces/<mountName>/ */
    public ?string $mountName = null;

    /** @var int|null The drive space that holds the file */
    public ?int $driveSpaceId = null;

    /** @var int|null The drive node of the file, when the status or a commit names it */
    public ?int $driveNodeId = null;

    /** @var int|null The drive version a commit inside the call gave the content */
    public ?int $driveFileVersionId = null;

    /** @var int|null The drive version the change is based on (the committed base) */
    public ?int $previousDriveFileVersionId = null;

    /** @var string|null One of the DIFF_STATE_* constants the store decided; null = the texts decide */
    public ?string $diffState = null;

    /** @var string|null The text before the change, when the store read it (never serialized, never stored) */
    #[HideProperty]
    public ?string $textBefore = null;

    /** @var string|null The text after the change, when the store read it (never serialized, never stored) */
    #[HideProperty]
    public ?string $textAfter = null;

    public function uniqueKey(): string
    {
        return self::uniqueKeyStatic($this->changeType . ':' . $this->path);
    }
}
