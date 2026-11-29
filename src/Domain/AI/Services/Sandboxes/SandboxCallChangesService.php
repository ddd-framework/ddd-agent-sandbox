<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxCallChangeBudget;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChange;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChanges;
use DDD\Domain\AI\Entities\Sandboxes\SandboxFolderKnownCheck;
use DDD\Infrastructure\Libs\Config;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;
use Psr\Log\LoggerInterface;
use Throwable;

/**
 * The typed changes of one call ({@see SandboxDriveChange}) for a caller that records them: which texts are read to
 * compare the content before and after, under the limits of the call, and which folders the call created.
 *
 * The store of the workspace knows where the bytes are (the runner's file, a cached blob, a stored content); this
 * service decides whether they are read at all: text only, a size per side, a number of files and a time per call.
 * Past a limit the change keeps its facts (path, sizes, sha256) and names why it has no texts
 * ({@see SandboxDriveChange::$diffState}). A failed read never fails the call: it is logged and the change has no texts.
 *
 * The limits are the keys of `AI.fileChanges` (the recorder's configuration); without them the defaults below apply.
 */
class SandboxCallChangesService extends Service
{
    /** @var string The configuration the limits are read from */
    public const string CONFIG_KEY = 'AI.fileChanges';

    /** @var int The most bytes of one text, without `textMaxBytesPerSide` */
    public const int DEFAULT_TEXT_MAX_BYTES_PER_SIDE = 400_000;

    /** @var int The files of one call whose texts are read, without `maxDiffedFilesPerCall` */
    public const int DEFAULT_MAX_DIFFED_FILES_PER_CALL = 20;

    /** @var int The milliseconds the reads of one call may take, without `diffTimeBudgetMilliseconds` */
    public const int DEFAULT_DIFF_TIME_BUDGET_MILLISECONDS = 1_500;

    /** @var int The most folders one call is said to have created */
    public const int MAX_CREATED_DIRECTORIES_PER_CALL = 50;

    /** @var string[] File name endings whose content is never a text: such a change is not read */
    public const array BINARY_FILE_EXTENSIONS = [
        'png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'ico', 'tif', 'tiff', 'heic', 'avif', 'psd',
        'pdf', 'xlsx', 'xls', 'xlsm', 'docx', 'doc', 'pptx', 'ppt', 'odt', 'ods', 'odp',
        'zip', 'gz', 'tgz', 'bz2', 'xz', 'zst', '7z', 'rar', 'tar', 'jar',
        'mp3', 'mp4', 'm4a', 'mov', 'avi', 'mkv', 'webm', 'wav', 'ogg', 'flac',
        'woff', 'woff2', 'ttf', 'otf', 'eot',
        'sqlite', 'db', 'parquet', 'feather', 'pkl', 'pickle', 'npy', 'npz', 'pyc', 'so', 'o', 'a', 'bin', 'exe', 'dll', 'class', 'wasm',
    ];

    /**
     * @return bool Whether the recorder's configuration switches the record off
     */
    public function isRecordingEnabled(): bool
    {
        $enabled = $this->readLimit('enabled');
        return $enabled === null || (bool)$enabled;
    }

    /**
     * @return SandboxCallChangeBudget the limits of one call, starting now
     */
    public function startBudget(): SandboxCallChangeBudget
    {
        return SandboxCallChangeBudget::start(
            (int)($this->readLimit('textMaxBytesPerSide') ?? static::DEFAULT_TEXT_MAX_BYTES_PER_SIDE),
            (int)($this->readLimit('maxDiffedFilesPerCall') ?? static::DEFAULT_MAX_DIFFED_FILES_PER_CALL),
            (int)($this->readLimit('diffTimeBudgetMilliseconds') ?? static::DEFAULT_DIFF_TIME_BUDGET_MILLISECONDS)
        );
    }

    /**
     * @param string $path
     * @return bool Whether the file name says the content is no text
     */
    public function isKnownBinaryPath(string $path): bool
    {
        $extension = strtolower(pathinfo($path, PATHINFO_EXTENSION));
        return $extension !== '' && in_array($extension, static::BINARY_FILE_EXTENSIONS, true);
    }

    /**
     * Fills the texts of one change: the content before a changed or deleted file and the content after a new or
     * changed one. A text the call holds already is taken as it is; everything else is read through the two readers,
     * and only while the limits of the call allow it. Otherwise the change says why it has no texts:
     *
     * - a file name of a binary format: BINARY, nothing is read;
     * - a side larger than the text limit: TOO_LARGE, nothing is read;
     * - the files or the time of the call are used up, a side cannot be read, or the file changed again since its
     *   sha256 was taken: UNAVAILABLE;
     * - a folder, or a rename that left the content as it was: NONE.
     *
     * A deleted file whose old content is gone keeps no state: there is nothing to show for it. Never throws.
     *
     * @param SandboxDriveChange $sandboxDriveChange filled here
     * @param SandboxCallChangeBudget $sandboxCallChangeBudget
     * @param callable|null $readBytesBefore `fn(SandboxCallChangeBudget): ?string` the content before; null = no source
     * @param callable|null $readBytesAfter `fn(SandboxCallChangeBudget): ?string` the content after; null = no source
     * @param string|null $knownTextBefore the content before, when the call read it itself right before its write
     * @param string|null $knownTextAfter the content the call wrote itself
     * @return void
     */
    public function readTextsOfChange(
        SandboxDriveChange $sandboxDriveChange,
        SandboxCallChangeBudget $sandboxCallChangeBudget,
        ?callable $readBytesBefore,
        ?callable $readBytesAfter,
        ?string $knownTextBefore = null,
        ?string $knownTextAfter = null
    ): void {
        if ($sandboxDriveChange->diffState !== null) {
            return;
        }
        $changeType = $sandboxDriveChange->changeType;
        if ($changeType === SandboxDriveChange::CHANGE_DIRECTORY_CREATED) {
            $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_NONE;
            return;
        }
        if ($changeType === SandboxDriveChange::CHANGE_RENAMED
            && ($sandboxDriveChange->sha256Before === null || $sandboxDriveChange->sha256Before === $sandboxDriveChange->sha256After)) {
            $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_NONE;
            return;
        }
        $needsBefore = $changeType !== SandboxDriveChange::CHANGE_ADDED;
        $needsAfter = $changeType !== SandboxDriveChange::CHANGE_DELETED;
        $textBefore = null;
        $textAfter = null;
        if ($needsBefore && $knownTextBefore !== null) {
            // read by the call itself right before it wrote: the true content before, whatever was seen earlier
            $textBefore = $knownTextBefore;
            $sandboxDriveChange->sha256Before = hash('sha256', $knownTextBefore);
            $sandboxDriveChange->sizeBefore = strlen($knownTextBefore);
        }
        if ($needsAfter && $knownTextAfter !== null
            && ($sandboxDriveChange->sha256After === null || hash('sha256', $knownTextAfter) === $sandboxDriveChange->sha256After)) {
            $textAfter = $knownTextAfter;
        }
        $isBeforeMissing = $needsBefore && $textBefore === null;
        $isAfterMissing = $needsAfter && $textAfter === null;
        if ($isBeforeMissing || $isAfterMissing) {
            if ($this->isKnownBinaryPath($sandboxDriveChange->path)) {
                $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_BINARY;
                return;
            }
            if ($isAfterMissing && !$sandboxCallChangeBudget->isWithinTextLimit($sandboxDriveChange->sizeBytes)) {
                $sandboxDriveChange->diffState = $sandboxDriveChange->sizeBytes === null ? SandboxDriveChange::DIFF_STATE_UNAVAILABLE : SandboxDriveChange::DIFF_STATE_TOO_LARGE;
                return;
            }
            if ($isBeforeMissing && $sandboxDriveChange->sizeBefore !== null && !$sandboxCallChangeBudget->isWithinTextLimit($sandboxDriveChange->sizeBefore)) {
                $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_TOO_LARGE;
                return;
            }
            if (($isBeforeMissing && ($readBytesBefore === null || $sandboxDriveChange->sizeBefore === null)) || ($isAfterMissing && $readBytesAfter === null)) {
                $this->markTextsUnavailable($sandboxDriveChange);
                return;
            }
            if (!$sandboxCallChangeBudget->isTimeLeft() || !$sandboxCallChangeBudget->takeFile()) {
                $this->markTextsUnavailable($sandboxDriveChange);
                return;
            }
            try {
                if ($isBeforeMissing) {
                    $textBefore = $readBytesBefore($sandboxCallChangeBudget);
                }
                if ($isAfterMissing && (!$isBeforeMissing || $textBefore !== null)) {
                    $textAfter = $sandboxCallChangeBudget->isTimeLeft() ? $readBytesAfter($sandboxCallChangeBudget) : null;
                }
            } catch (Throwable $readFailure) {
                $this->getLogger()->warning(sprintf(
                    'sandboxWorkspace.callChanges: the texts of a changed file were not read (%s: %s); the change is recorded without them',
                    get_class($readFailure),
                    mb_substr($readFailure->getMessage(), 0, 300)
                ));
                $this->markTextsUnavailable($sandboxDriveChange);
                return;
            }
        }
        if (($needsBefore && $textBefore === null) || ($needsAfter && $textAfter === null)) {
            $this->markTextsUnavailable($sandboxDriveChange);
            return;
        }
        if (($textBefore !== null && strlen($textBefore) > $sandboxCallChangeBudget->textMaxBytesPerSide)
            || ($textAfter !== null && strlen($textAfter) > $sandboxCallChangeBudget->textMaxBytesPerSide)) {
            $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_TOO_LARGE;
            return;
        }
        if ($textAfter !== null && $sandboxDriveChange->sha256After !== null && hash('sha256', $textAfter) !== $sandboxDriveChange->sha256After) {
            // the file changed again after its sha256 was taken: its text belongs to a later change
            $this->markTextsUnavailable($sandboxDriveChange);
            return;
        }
        $sandboxDriveChange->textBefore = $textBefore;
        $sandboxDriveChange->textAfter = $textAfter;
    }

    /**
     * The folders a call created: for every new file, each folder above it that was not there before, the highest
     * first. A folder below a new folder is new as well and is not asked for. At most
     * {@see MAX_CREATED_DIRECTORIES_PER_CALL} folders; a folder is named once.
     *
     * @param string[] $addedPaths the paths of the files the call added
     * @param SandboxFolderKnownCheck $folderKnownCheck whether a folder was there before the call
     * @return SandboxDriveChanges one DIRECTORY_CREATED change per new folder, without mount facts
     */
    public function buildCreatedDirectoryChanges(array $addedPaths, SandboxFolderKnownCheck $folderKnownCheck): SandboxDriveChanges
    {
        $isKnownByFolder = [];
        $createdDirectoryChanges = new SandboxDriveChanges();
        foreach ($addedPaths as $addedPath) {
            $isBelowNewFolder = false;
            foreach (static::listParentFolders((string)$addedPath) as $folderPath) {
                if (!isset($isKnownByFolder[$folderPath])) {
                    $isKnownByFolder[$folderPath] = !$isBelowNewFolder && $folderKnownCheck->isFolderKnown($folderPath);
                    if (!$isKnownByFolder[$folderPath]) {
                        if ($createdDirectoryChanges->count() >= static::MAX_CREATED_DIRECTORIES_PER_CALL) {
                            return $createdDirectoryChanges;
                        }
                        $sandboxDriveChange = new SandboxDriveChange();
                        $sandboxDriveChange->path = $folderPath;
                        $sandboxDriveChange->changeType = SandboxDriveChange::CHANGE_DIRECTORY_CREATED;
                        $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_NONE;
                        $createdDirectoryChanges->add($sandboxDriveChange);
                    }
                }
                $isBelowNewFolder = !$isKnownByFolder[$folderPath];
            }
        }
        return $createdDirectoryChanges;
    }

    /**
     * @param string $path a relative file path
     * @return string[] the folders above it, the highest first (`a/b/c.txt` → `a`, `a/b`)
     */
    public static function listParentFolders(string $path): array
    {
        $segments = array_values(array_filter(explode('/', $path), static fn(string $segment): bool => $segment !== ''));
        array_pop($segments);
        $parentFolders = [];
        $folderPath = '';
        foreach ($segments as $segment) {
            $folderPath = $folderPath === '' ? $segment : $folderPath . '/' . $segment;
            $parentFolders[] = $folderPath;
        }
        return $parentFolders;
    }

    /**
     * A change whose texts could not be read: a deleted file keeps no state (nothing to show), every other change
     * says its texts are unavailable.
     *
     * @param SandboxDriveChange $sandboxDriveChange
     * @return void
     */
    protected function markTextsUnavailable(SandboxDriveChange $sandboxDriveChange): void
    {
        if ($sandboxDriveChange->changeType !== SandboxDriveChange::CHANGE_DELETED) {
            $sandboxDriveChange->diffState = SandboxDriveChange::DIFF_STATE_UNAVAILABLE;
        }
    }

    /**
     * @param string $name a key of {@see CONFIG_KEY}
     * @return mixed the configured value; null without one
     */
    protected function readLimit(string $name): mixed
    {
        $configNode = Config::get(static::CONFIG_KEY);
        return is_array($configNode) ? ($configNode[$name] ?? null) : null;
    }

    /**
     * @return LoggerInterface
     */
    protected function getLogger(): LoggerInterface
    {
        return DDDService::instance()->getLogger();
    }
}
