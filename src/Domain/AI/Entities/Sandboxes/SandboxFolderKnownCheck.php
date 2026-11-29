<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * Answers whether a folder was there before a call ({@see
 * \DDD\Domain\AI\Services\Sandboxes\SandboxCallChangesService::buildCreatedDirectoryChanges()}).
 */
interface SandboxFolderKnownCheck
{
    /**
     * @param string $folderPath a relative folder path
     * @return bool whether the folder was there before the call
     */
    public function isFolderKnown(string $folderPath): bool;
}
