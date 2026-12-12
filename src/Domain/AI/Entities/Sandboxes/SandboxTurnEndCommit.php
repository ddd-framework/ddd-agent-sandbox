<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * The commit at the end of a conversation's turn on a live workspace: its summary line and the results it made
 * visible — the files of `out/` it committed, as references of the agent drive store that shows them
 * (`drive/<node id>`), so the turn's end can show the ones no card of the turn showed.
 */
class SandboxTurnEndCommit extends ValueObject
{
    /** @var string|null The summary line; null when nothing was to do */
    public ?string $summaryLine = null;

    /** @var string The agent drive store the references belong to ('' without references) */
    public string $fileStoreName = '';

    /** @var string[] The committed files of `out/` (not removed), e.g. `drive/812`, in commit order */
    public array $resultFileReferences = [];

    /**
     * @param string|null $summaryLine
     * @return static
     */
    public static function ofSummaryLine(?string $summaryLine): static
    {
        $sandboxTurnEndCommit = new static();
        $sandboxTurnEndCommit->summaryLine = $summaryLine;
        return $sandboxTurnEndCommit;
    }

    public function hasResultFiles(): bool
    {
        return $this->fileStoreName !== '' && $this->resultFileReferences !== [];
    }
}
