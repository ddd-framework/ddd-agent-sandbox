<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallChangeBudget;
use DDD\Domain\AI\Services\Sandboxes\SandboxCallChangesService;

/** The limits of a call set by a test instead of the configuration */
class LimitedSandboxCallChangesService extends SandboxCallChangesService
{
    public int $textMaxBytesPerSide = self::DEFAULT_TEXT_MAX_BYTES_PER_SIDE;

    public int $maxDiffedFilesPerCall = self::DEFAULT_MAX_DIFFED_FILES_PER_CALL;

    public int $diffTimeBudgetMilliseconds = self::DEFAULT_DIFF_TIME_BUDGET_MILLISECONDS;

    public function startBudget(): SandboxCallChangeBudget
    {
        return SandboxCallChangeBudget::start($this->textMaxBytesPerSide, $this->maxDiffedFilesPerCall, $this->diffTimeBudgetMilliseconds);
    }
}
