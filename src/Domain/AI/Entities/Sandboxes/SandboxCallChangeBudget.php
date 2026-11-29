<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * What one call may spend on reading the texts of the files it changed: a number of files, a size per text and a time.
 * Past any of them a change is recorded without its texts.
 */
class SandboxCallChangeBudget
{
    /** @var int The most bytes of one text (the content before or after a change) */
    public int $textMaxBytesPerSide = 400_000;

    /** @var int The files whose texts may still be read */
    public int $filesLeft = 20;

    /** @var int The milliseconds the reads of the call may take together */
    public int $timeBudgetMilliseconds = 1_500;

    /** @var int|float hrtime(true) when the budget started */
    public int|float $startedAt = 0;

    /**
     * @param int $textMaxBytesPerSide
     * @param int $maxFiles
     * @param int $timeBudgetMilliseconds
     * @return static a budget that starts now
     */
    public static function start(int $textMaxBytesPerSide, int $maxFiles, int $timeBudgetMilliseconds): static
    {
        $sandboxCallChangeBudget = new static();
        $sandboxCallChangeBudget->textMaxBytesPerSide = max(0, $textMaxBytesPerSide);
        $sandboxCallChangeBudget->filesLeft = max(0, $maxFiles);
        $sandboxCallChangeBudget->timeBudgetMilliseconds = max(0, $timeBudgetMilliseconds);
        $sandboxCallChangeBudget->startedAt = hrtime(true);
        return $sandboxCallChangeBudget;
    }

    /**
     * @return int the milliseconds used since the start
     */
    public function getElapsedMilliseconds(): int
    {
        return (int)((hrtime(true) - $this->startedAt) / 1_000_000);
    }

    /**
     * @return bool Whether another read may start
     */
    public function isTimeLeft(): bool
    {
        return $this->getElapsedMilliseconds() < $this->timeBudgetMilliseconds;
    }

    /**
     * @return int the seconds a read that starts now may take (at least one)
     */
    public function getRemainingSeconds(): int
    {
        return max(1, (int)ceil(($this->timeBudgetMilliseconds - $this->getElapsedMilliseconds()) / 1000));
    }

    /**
     * Takes one of the files whose texts may be read.
     *
     * @return bool false when the files of the call are used up
     */
    public function takeFile(): bool
    {
        if ($this->filesLeft <= 0) {
            return false;
        }
        $this->filesLeft--;
        return true;
    }

    /**
     * @param int|null $sizeBytes
     * @return bool Whether a content of that size is read as a text; a missing size is not
     */
    public function isWithinTextLimit(?int $sizeBytes): bool
    {
        return $sizeBytes !== null && $sizeBytes >= 0 && $sizeBytes <= $this->textMaxBytesPerSide;
    }
}
