<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The parts of the reference of a detached command (`<sandboxId>:<execId>`, {@see SandboxDetachedExec::buildReference()})
 * and, read from a background job, the workspace it runs in
 * ({@see \DDD\Domain\AI\Services\Sandboxes\Agents\BackgroundJobs\SandboxExecBackgroundJobProviderService::parseJobReference()}).
 *
 * @phpstan-consistent-constructor
 */
class SandboxDetachedExecReference extends ValueObject
{
    /** @var string|null The workspace the command runs in; null for a reference read without its job */
    public ?string $workspaceKey = null;

    /** @var string The sandbox id (service) or session id (direct) the command runs in */
    public string $sandboxId = '';

    /** @var string The exec id (service) or the job id (direct) */
    public string $execId = '';

    /**
     * @param string $sandboxId
     * @param string $execId
     * @param string|null $workspaceKey
     * @return static
     */
    public static function create(string $sandboxId, string $execId, ?string $workspaceKey = null): static
    {
        $sandboxDetachedExecReference = new static();
        $sandboxDetachedExecReference->sandboxId = $sandboxId;
        $sandboxDetachedExecReference->execId = $execId;
        $sandboxDetachedExecReference->workspaceKey = $workspaceKey;
        return $sandboxDetachedExecReference;
    }

    /**
     * @return string `<sandboxId>:<execId>`
     */
    public function buildReference(): string
    {
        return SandboxDetachedExec::buildReferenceOf($this->sandboxId, $this->execId);
    }

    public function uniqueKey(): string
    {
        return self::uniqueKeyStatic(md5((string)$this->workspaceKey . "\n" . $this->buildReference()));
    }
}
