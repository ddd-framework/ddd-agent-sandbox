<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Services\Sandboxes\SandboxCallSessionFactsListener;

/** Keeps every notice of the session facts of a call, in order */
class RecordingSandboxCallSessionFactsListener implements SandboxCallSessionFactsListener
{
    /** @var string[] One line per notice: `claimed=<0|1> restarted=<0|1>` */
    public array $noticeLines = [];

    /** @var int[] The claim milliseconds of each notice */
    public array $claimMillisecondsOfNotices = [];

    public function noteSessionFactsOfCall(bool $claimedSession, bool $restartedSession, int $claimMilliseconds): void
    {
        $this->noticeLines[] = sprintf('claimed=%d restarted=%d', $claimedSession ? 1 : 0, $restartedSession ? 1 : 0);
        $this->claimMillisecondsOfNotices[] = $claimMilliseconds;
    }
}
