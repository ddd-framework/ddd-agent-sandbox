<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The mark of a command that runs on in a session after its caller stopped following it: a foreground exec detached
 * after its window ({@see \DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService::runShellCommandDetachable()}), or
 * a background job someone observes. While a mark with a deadline in the future stands, the idle release leaves the
 * session alone; a forgotten mark holds it at most until {@see $deadlineAt}.
 *
 * Kept in the shared cache beside the session ({@see SandboxDetachedExecs}), bound to the session id: a new session
 * of the workspace never inherits the marks of an old one.
 *
 * @phpstan-consistent-constructor
 */
class SandboxDetachedExec extends ValueObject
{
    /**
     * @var int Seconds after its start during which a mark without an unreported job is kept: the detach window (30 s)
     *     and the registration of the job that follows the mark may still run
     */
    public const int REGISTRATION_GRACE_SECONDS = 120;

    /** @var string The exec id (service) or the job id (direct) */
    public string $execId = '';

    /** @var string The sandbox id (service) or session id (direct) the command runs in */
    public string $sandboxId = '';

    /** @var string The shell the command occupies; '' for a job that runs beside the shells (direct) */
    public string $shellName = '';

    /** @var string The conversation whose call started the command */
    public string $conversationKey = '';

    /** @var int Unix seconds of the start */
    public int $startedAt = 0;

    /** @var int Unix seconds after which the command cannot run any more (its timeout plus a margin) */
    public int $deadlineAt = 0;

    public static function create(string $execId, string $sandboxId, string $shellName, string $conversationKey, int $startedAt, int $deadlineAt): static
    {
        $sandboxDetachedExec = new static();
        $sandboxDetachedExec->execId = $execId;
        $sandboxDetachedExec->sandboxId = $sandboxId;
        $sandboxDetachedExec->shellName = $shellName;
        $sandboxDetachedExec->conversationKey = $conversationKey;
        $sandboxDetachedExec->startedAt = $startedAt;
        $sandboxDetachedExec->deadlineAt = $deadlineAt;
        return $sandboxDetachedExec;
    }

    /**
     * @param array<string, mixed> $cachedForm
     * @return static
     */
    public static function fromCachedForm(array $cachedForm): static
    {
        return static::create(
            (string)($cachedForm['execId'] ?? ''),
            (string)($cachedForm['sandboxId'] ?? ''),
            (string)($cachedForm['shellName'] ?? ''),
            (string)($cachedForm['conversationKey'] ?? ''),
            (int)($cachedForm['startedAt'] ?? 0),
            (int)($cachedForm['deadlineAt'] ?? 0)
        );
    }

    /**
     * @return array<string, string|int> the record the cache keeps (scalars only)
     */
    public function toCachedForm(): array
    {
        return [
            'execId' => $this->execId,
            'sandboxId' => $this->sandboxId,
            'shellName' => $this->shellName,
            'conversationKey' => $this->conversationKey,
            'startedAt' => $this->startedAt,
            'deadlineAt' => $this->deadlineAt,
        ];
    }

    /**
     * @param int $now unix seconds
     * @return bool whether the command may still run
     */
    public function isBeforeDeadline(int $now): bool
    {
        return $this->deadlineAt > $now;
    }

    /**
     * A mark is written before its job is registered: a reader that finds no job for a young mark leaves it alone (its
     * registration may still run in another process).
     *
     * @param int $now unix seconds
     * @return bool whether the job of the command may still be in its registration
     */
    public function mayStillBeRegistering(int $now): bool
    {
        return $now - $this->startedAt < static::REGISTRATION_GRACE_SECONDS;
    }

    /**
     * @return string `<sandboxId>:<execId>`, the reference a caller registers the command under
     */
    public function buildReference(): string
    {
        return static::buildReferenceOf($this->sandboxId, $this->execId);
    }

    public static function buildReferenceOf(string $sandboxId, string $execId): string
    {
        return $sandboxId . ':' . $execId;
    }

    /**
     * @param string $reference `<sandboxId>:<execId>`
     * @return SandboxDetachedExecReference|null sandbox id and exec id (no workspace key); null for no such reference
     */
    public static function parseReference(string $reference): ?SandboxDetachedExecReference
    {
        $separatorPosition = strpos($reference, ':');
        if ($separatorPosition === false || $separatorPosition === 0 || $separatorPosition === strlen($reference) - 1) {
            return null;
        }
        return SandboxDetachedExecReference::create(substr($reference, 0, $separatorPosition), substr($reference, $separatorPosition + 1));
    }

    public static function uniqueKeyForExecId(string $execId): string
    {
        return self::uniqueKeyStatic(md5($execId));
    }

    public function uniqueKey(): string
    {
        return static::uniqueKeyForExecId($this->execId);
    }
}
