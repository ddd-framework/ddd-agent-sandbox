<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Exceptions\Sandboxes;

use DDD\Infrastructure\Exceptions\InternalErrorException;

/**
 * A drive save of a sandbox workspace that saved every change but some paths: each failed path stays unsaved in the
 * workspace (the next save stages and sends it again), every other change of the save is saved. Thrown by the save
 * after it ran to its end; a commit that follows commits the saved changes without the failed paths and reports
 * those as not saved ({@see \DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService::commitDriveChanges()}).
 */
class SandboxDriveSaveIncompleteException extends InternalErrorException
{
    /** @var string[] the paths that were not saved, in the order of the save */
    public array $failedPaths = [];

    /** @var string[] one line per failed path: `<path>: <reason>` */
    public array $failedLines = [];

    /**
     * @param array<string, string> $failedLinesByPath the failed line by path
     */
    public static function fromFailedLines(array $failedLinesByPath): static
    {
        $sandboxDriveSaveIncompleteException = new static(
            'The drive save failed for ' . implode('; ', array_slice(array_values($failedLinesByPath), 0, 5))
            . (count($failedLinesByPath) > 5 ? sprintf(' (and %d more)', count($failedLinesByPath) - 5) : '')
            . '. Those changes stay in the workspace and are saved again by the next call or the turn end; every other change is saved.'
        );
        $sandboxDriveSaveIncompleteException->failedPaths = array_map('strval', array_keys($failedLinesByPath));
        $sandboxDriveSaveIncompleteException->failedLines = array_values($failedLinesByPath);
        return $sandboxDriveSaveIncompleteException;
    }
}
