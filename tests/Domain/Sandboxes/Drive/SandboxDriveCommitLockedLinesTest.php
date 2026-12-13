<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\CloudDrive\Entities\WorkingCopies\DriveCommitResult;
use DDD\Tests\AgentSandbox\Fakes\Drive\LockedLinesDriveCommitResult;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * `drive commit` names a version above the drive's scan limit at once: every line of the commit result's
 * `lockedLines` becomes a `locked:` line of the CLI message, after the refusals; a commit result without the property
 * (an older ddd-clouddrive) gives none.
 */
class SandboxDriveCommitLockedLinesTest extends TestCase
{
    public function testEveryLockedLineIsSaidAfterTheRefusals(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $driveCommitResult = new LockedLinesDriveCommitResult();
        $driveCommitResult->refusedLines = ['out/a.txt: not saved'];
        $driveCommitResult->lockedLines = [
            'video/raw.mov v3: 66.6 MB is above the scan limit of 25 MB',
            'video/b.mov v1: 30 MB is above the scan limit of 25 MB',
        ];

        $message = $driveStore->buildCommitMessageForCliForTest($driveCommitResult);

        self::assertSame(
            "refused: out/a.txt: not saved\n"
            . "locked: video/raw.mov v3: 66.6 MB is above the scan limit of 25 MB\n"
            . 'locked: video/b.mov v1: 30 MB is above the scan limit of 25 MB',
            $message
        );
    }

    public function testACommitResultWithoutLockedLinesGivesNoLockedLine(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();

        self::assertSame('', $driveStore->buildCommitMessageForCliForTest(new DriveCommitResult()));
        self::assertSame('', $driveStore->buildCommitMessageForCliForTest(new LockedLinesDriveCommitResult()));
    }
}
