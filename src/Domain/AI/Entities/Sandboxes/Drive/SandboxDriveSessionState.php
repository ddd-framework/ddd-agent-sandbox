<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

/**
 * The drive side of a live session (kept in the shared cache beside the session, valid for its session id only): the
 * own drive and its working copy, the mounts, the operator, and per conversation the turn whose pull ran.
 */
class SandboxDriveSessionState
{
    public string $workspaceKey = '';

    /** @var string The runner session this state belongs to */
    public string $sessionId = '';

    /** @var int The agent space; 0 for an eval key on its scratch drive without a space */
    public int $agentSpaceId = 0;

    public int $operatorAccountId = 0;

    /** @var int The own drive: /workspace is its working copy */
    public int $driveSpaceId = 0;

    public int $driveWorkingCopyId = 0;

    public SandboxDriveMountStates $mountStates;

    /** @var int The turns whose pull ran that the state remembers; past it the oldest go */
    public const int MAX_PULLED_TURN_MARKS = 32;

    /** @var string[] the turn key whose pull ran last, by conversation key */
    public array $pulledTurnsByConversation = [];

    /**
     * @var string[] every turn whose pull ran, newest last, as `<conversation key> <turn key>` ({@see buildPulledTurnMark()}):
     *     the calls of one delegation tree share a conversation key while each sub-agent has a turn key of its own, so
     *     a parent's turn and its sub-agents' turns take turns at the workspace; each pulls once, not at every switch
     */
    public array $pulledTurnMarks = [];

    public function __construct()
    {
        $this->mountStates = new SandboxDriveMountStates();
    }

    /**
     * @param array<string, mixed> $cachedValue
     * @return static
     */
    public static function fromCachedValue(array $cachedValue): static
    {
        $sandboxDriveSessionState = new static();
        $sandboxDriveSessionState->workspaceKey = (string)($cachedValue['workspaceKey'] ?? '');
        $sandboxDriveSessionState->sessionId = (string)($cachedValue['sessionId'] ?? '');
        $sandboxDriveSessionState->agentSpaceId = (int)($cachedValue['agentSpaceId'] ?? 0);
        $sandboxDriveSessionState->operatorAccountId = (int)($cachedValue['operatorAccountId'] ?? 0);
        $sandboxDriveSessionState->driveSpaceId = (int)($cachedValue['driveSpaceId'] ?? 0);
        $sandboxDriveSessionState->driveWorkingCopyId = (int)($cachedValue['driveWorkingCopyId'] ?? 0);
        $sandboxDriveSessionState->mountStates = SandboxDriveMountStates::fromCachedValues((array)($cachedValue['mounts'] ?? []));
        $sandboxDriveSessionState->pulledTurnsByConversation = array_map('strval', (array)($cachedValue['pulledTurnsByConversation'] ?? []));
        $sandboxDriveSessionState->pulledTurnMarks = array_values(array_map('strval', (array)($cachedValue['pulledTurnMarks'] ?? [])));
        return $sandboxDriveSessionState;
    }

    /**
     * @return array<string, mixed>
     */
    public function toCachedValue(): array
    {
        return [
            'workspaceKey' => $this->workspaceKey,
            'sessionId' => $this->sessionId,
            'agentSpaceId' => $this->agentSpaceId,
            'operatorAccountId' => $this->operatorAccountId,
            'driveSpaceId' => $this->driveSpaceId,
            'driveWorkingCopyId' => $this->driveWorkingCopyId,
            'mounts' => $this->mountStates->toCachedValues(),
            'pulledTurnsByConversation' => $this->pulledTurnsByConversation,
            'pulledTurnMarks' => $this->pulledTurnMarks,
        ];
    }

    /** Whether the pull of this turn of the conversation ran already (a state of an older process knows the last turn only) */
    public function hasPulledTurn(string $conversationKey, string $turnKey): bool
    {
        return ($this->pulledTurnsByConversation[$conversationKey] ?? null) === $turnKey
            || in_array(static::buildPulledTurnMark($conversationKey, $turnKey), $this->pulledTurnMarks, true);
    }

    /** Notes that the pull of this turn of the conversation ran */
    public function notePulledTurn(string $conversationKey, string $turnKey): void
    {
        $this->pulledTurnsByConversation[$conversationKey] = $turnKey;
        $pulledTurnMark = static::buildPulledTurnMark($conversationKey, $turnKey);
        $this->pulledTurnMarks = array_values(array_filter($this->pulledTurnMarks, static fn(string $existingMark): bool => $existingMark !== $pulledTurnMark));
        $this->pulledTurnMarks[] = $pulledTurnMark;
        if (count($this->pulledTurnMarks) > static::MAX_PULLED_TURN_MARKS) {
            $this->pulledTurnMarks = array_slice($this->pulledTurnMarks, -static::MAX_PULLED_TURN_MARKS);
        }
    }

    public static function buildPulledTurnMark(string $conversationKey, string $turnKey): string
    {
        return $conversationKey . ' ' . $turnKey;
    }
}
