<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Infrastructure\Exceptions\ServiceUnavailableException;
use PHPUnit\Framework\TestCase;
use RuntimeException;

/**
 * A busy drive (no free slot, after the drive client's own wait) is a transient refusal: a warning in the log, and a
 * `drive <verb>` of the sandbox CLI answers "busy, nothing was changed, run it again in N s" instead of a failure on
 * the agent host. A refusal without a retry hint (a missing configuration) is no transient refusal.
 */
class SandboxDriveBusyServiceTest extends TestCase
{
    public function testABusyDriveIsFoundAlsoBelowAWrapper(): void
    {
        // the drive client's refusal of a busy service is a Core ServiceUnavailableException with a retry hint
        $exceptionDetails = null;
        $busyRefusal = new ServiceUnavailableException('The drive is busy right now (no free slot for this call); nothing was changed. Retry this call in about 5 s.', $exceptionDetails, null, 5);
        $this->assertSame($busyRefusal, SandboxDriveWorkspaceStoreService::findTransientDriveRefusal($busyRefusal));
        $this->assertSame($busyRefusal, SandboxDriveWorkspaceStoreService::findTransientDriveRefusal(new RuntimeException('the pull failed', 0, $busyRefusal)));

        $notConfigured = new ServiceUnavailableException('The drive service API key is not configured.', $exceptionDetails);
        $this->assertNull(SandboxDriveWorkspaceStoreService::findTransientDriveRefusal($notConfigured), 'no retry hint: a fix, not time');
        $this->assertNull(SandboxDriveWorkspaceStoreService::findTransientDriveRefusal(new RuntimeException('boom')));
    }

    public function testTheCliAnswerOfABusyDriveSaysWhenToRunItAgain(): void
    {
        $exceptionDetails = null;
        $this->assertSame(
            'drive commit: the drive is busy right now (a temporary refusal); nothing was changed. Run `drive commit` again in about 5 s.',
            SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage('commit', new ServiceUnavailableException('busy', $exceptionDetails, null, 5))
        );
        $this->assertStringContainsString('in about 300 s', SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage('pull', new ServiceUnavailableException('busy', $exceptionDetails, null, 86400)));
    }
}
