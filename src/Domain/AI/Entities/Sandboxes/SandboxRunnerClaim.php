<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * A session a runner granted: its handle (pod address and session id over `direct`, sandbox URL, id and token over
 * `service`) and the claim answer (session id, uid, restored files; over `service` the create and restore answers).
 */
class SandboxRunnerClaim
{
    /** @var string direct: `ip:port` of the pod; service: the sandbox URL */
    public string $runnerAddress = '';

    /** @var string direct: the session id; service: the sandbox id */
    public string $sessionId = '';

    public int $restoredFiles = 0;

    /** @var array<string, mixed> The claim answer as it came (a live store reads its mode's part) */
    public array $claimAnswer = [];

    /** @var bool Service: the claim attached to a sandbox of the key that lives already (create answered
     * `created: false`, or its restore `ALREADY_RESTORED`): nothing was restored, the workspace is in it */
    public bool $isAttached = false;

    /** @var bool Whether this claim's create made the sandbox (direct: always; service: `created: true`). Only such a
     * sandbox is released when the claim fails afterwards (restore refused, the upload of the large files, the live
     * store's finish); one of `created: false` (another process may work in it) is never released for an own failure */
    public bool $isSelfCreated = true;

    protected SandboxRunnerHandle $runnerHandle;

    /**
     * The handle of the claim; a claim built from an address and a session id alone is a `direct` one.
     *
     * @return SandboxRunnerHandle
     */
    public function getRunnerHandle(): SandboxRunnerHandle
    {
        if (!isset($this->runnerHandle) || $this->runnerHandle->sandboxId !== $this->sessionId) {
            $this->runnerHandle = SandboxRunnerHandle::forDirectSession($this->runnerAddress, $this->sessionId);
        }
        return $this->runnerHandle;
    }

    /**
     * @param SandboxRunnerHandle $sandboxRunnerHandle
     * @return void
     */
    public function setRunnerHandle(SandboxRunnerHandle $sandboxRunnerHandle): void
    {
        $this->runnerHandle = $sandboxRunnerHandle;
        $this->sessionId = $sandboxRunnerHandle->sandboxId;
        $this->runnerAddress = $sandboxRunnerHandle->getAddress();
    }
}
