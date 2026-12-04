<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The detached commands of one session ({@see SandboxDetachedExec}), one per exec id. The shared cache keeps them per
 * workspace together with the session id they belong to ({@see toCachedForm()}).
 *
 * @property SandboxDetachedExec[] $elements
 * @method SandboxDetachedExec|null first()
 * @method SandboxDetachedExec|null getByUniqueKey(string $uniqueKey)
 * @method SandboxDetachedExec[] getElements()
 */
class SandboxDetachedExecs extends ObjectSet
{
    /**
     * The marks the cache holds for a workspace, when they belong to the session `$sessionId`.
     *
     * @param mixed $cachedValue `{sessionId, execs: [...]}`
     * @param string $sessionId the session the workspace is bound to now
     * @return static empty for no value or the marks of another session
     */
    public static function fromCachedValue(mixed $cachedValue, string $sessionId): static
    {
        $sandboxDetachedExecs = new static();
        if (!is_array($cachedValue) || $sessionId === '' || ($cachedValue['sessionId'] ?? null) !== $sessionId) {
            return $sandboxDetachedExecs;
        }
        foreach ((array)($cachedValue['execs'] ?? []) as $cachedForm) {
            if (is_array($cachedForm) && ($cachedForm['execId'] ?? '') !== '') {
                $sandboxDetachedExec = SandboxDetachedExec::fromCachedForm($cachedForm);
                $sandboxDetachedExecs->add($sandboxDetachedExec);
            }
        }
        return $sandboxDetachedExecs;
    }

    /**
     * @param string $sessionId
     * @return array{sessionId: string, execs: array<int, array<string, string|int>>}
     */
    public function toCachedValue(string $sessionId): array
    {
        $execs = [];
        foreach ($this->getElements() as $sandboxDetachedExec) {
            $execs[] = $sandboxDetachedExec->toCachedForm();
        }
        return ['sessionId' => $sessionId, 'execs' => $execs];
    }

    public function findByExecId(string $execId): ?SandboxDetachedExec
    {
        return $this->getByUniqueKey(SandboxDetachedExec::uniqueKeyForExecId($execId));
    }

    public function removeExecId(string $execId): void
    {
        $sandboxDetachedExec = $this->findByExecId($execId);
        if ($sandboxDetachedExec !== null) {
            $this->remove($sandboxDetachedExec);
        }
    }

    /**
     * @param int $now unix seconds
     * @return static the marks whose command may still run
     */
    public function filterBeforeDeadline(int $now): static
    {
        $sandboxDetachedExecs = new static();
        foreach ($this->getElements() as $sandboxDetachedExec) {
            if ($sandboxDetachedExec->isBeforeDeadline($now)) {
                $sandboxDetachedExecs->add($sandboxDetachedExec);
            }
        }
        return $sandboxDetachedExecs;
    }

    /**
     * @param string $conversationKey
     * @return static the marks of one conversation
     */
    public function filterOfConversation(string $conversationKey): static
    {
        $sandboxDetachedExecs = new static();
        foreach ($this->getElements() as $sandboxDetachedExec) {
            if ($sandboxDetachedExec->conversationKey === $conversationKey) {
                $sandboxDetachedExecs->add($sandboxDetachedExec);
            }
        }
        return $sandboxDetachedExecs;
    }

    /**
     * @param string $shellName
     * @return SandboxDetachedExec|null the mark that occupies a shell
     */
    public function findByShellName(string $shellName): ?SandboxDetachedExec
    {
        foreach ($this->getElements() as $sandboxDetachedExec) {
            if ($sandboxDetachedExec->shellName !== '' && $sandboxDetachedExec->shellName === $shellName) {
                return $sandboxDetachedExec;
            }
        }
        return null;
    }
}
