<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobAdmission;
use DDD\Domain\Base\Entities\ValueObject;

/**
 * Whether a command of the `shell` tool may run detachable, and what the check found on the way
 * ({@see \DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage::decideDetaching()}): the refusal (null: it
 * may), the conversation's commands that run in the background, the place of the workspace's limit the command holds,
 * and the core's refused admission. Used only beside ddd-agents.
 *
 * @phpstan-consistent-constructor
 */
class SandboxDetachingDecision extends ValueObject
{
    /** @var string|null One of the package's `DETACHING_REFUSAL_*` constants; null when the command may detach */
    public ?string $refusal = null;

    /** @var string[] `#12` by exec id, per command of the conversation that runs in the background */
    public array $jobNumbersOfDetachedExecs = [];

    /** @var SandboxDetachedExec|null The place of the workspace's limit reserved for the command (only when it may detach) */
    public ?SandboxDetachedExec $reservedPlace = null;

    /** @var AgentBackgroundJobAdmission|null The core's admission when it refused the command */
    public ?AgentBackgroundJobAdmission $refusedAdmission = null;

    /**
     * @param string|null $refusal
     * @param string[] $jobNumbersOfDetachedExecs
     * @param SandboxDetachedExec|null $reservedPlace
     * @param AgentBackgroundJobAdmission|null $refusedAdmission
     * @return static
     */
    public static function create(?string $refusal, array $jobNumbersOfDetachedExecs = [], ?SandboxDetachedExec $reservedPlace = null, ?AgentBackgroundJobAdmission $refusedAdmission = null): static
    {
        $sandboxDetachingDecision = new static();
        $sandboxDetachingDecision->refusal = $refusal;
        $sandboxDetachingDecision->jobNumbersOfDetachedExecs = $jobNumbersOfDetachedExecs;
        $sandboxDetachingDecision->reservedPlace = $reservedPlace;
        $sandboxDetachingDecision->refusedAdmission = $refusedAdmission;
        return $sandboxDetachingDecision;
    }

    public function isDetachable(): bool
    {
        return $this->refusal === null;
    }
}
