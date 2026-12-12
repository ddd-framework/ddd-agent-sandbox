<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\AIConversation;

/**
 * Stands in for ddd-agents' `AgentTurnDeliverablesService` (2.9), which older ddd-agents versions do not have: records
 * every `showFilesCommittedAtTurnEnd()` call instead of writing a card.
 */
class RecordingAgentTurnDeliverablesService
{
    /** @var string[] The store name of each call */
    public array $storeNames = [];

    /** @var string[] The references of each call, joined by a comma */
    public array $joinedFileReferences = [];

    /** @var int[] The conversation id of each call */
    public array $conversationIds = [];

    /**
     * @param string[] $fileReferences
     */
    public function showFilesCommittedAtTurnEnd(AIConversation $conversation, string $storeName, array $fileReferences, ?string $title = null): null
    {
        $this->conversationIds[] = (int)($conversation->id ?? 0);
        $this->storeNames[] = $storeName;
        $this->joinedFileReferences[] = implode(',', $fileReferences);
        return null;
    }
}
