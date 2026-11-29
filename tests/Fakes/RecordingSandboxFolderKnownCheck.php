<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxFolderKnownCheck;

/**
 * A folder check that knows a fixed list of folders and records every folder it was asked for.
 */
class RecordingSandboxFolderKnownCheck implements SandboxFolderKnownCheck
{
    /** @var string[] The folders asked for, in order */
    public array $askedFolders = [];

    /**
     * @param string[] $knownFolders
     */
    public function __construct(protected array $knownFolders)
    {
    }

    public function isFolderKnown(string $folderPath): bool
    {
        $this->askedFolders[] = $folderPath;
        return in_array($folderPath, $this->knownFolders, true);
    }
}
