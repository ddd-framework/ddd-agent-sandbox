<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;

/** A commit result of a ddd-clouddrive that names locked versions (`lockedLines`), also where the installed one has none */
class LockedLinesDriveCommitResult extends DriveCommitResult
{
    /** @var string[] versions above the drive's scan limit, one line each */
    public array $lockedLines = [];
}
