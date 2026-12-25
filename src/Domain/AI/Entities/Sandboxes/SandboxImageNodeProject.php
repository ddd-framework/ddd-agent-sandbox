<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * A Node project whose locked dependencies the project's image holds: `package.json` and the lockfile of a folder of the
 * project, installed exactly as locked into a folder of the image. The project's sources are not part of it: a session
 * brings them and links `node_modules` to the installed ones.
 */
class SandboxImageNodeProject extends ValueObject
{
    public const string LOCKFILE_NPM = 'package-lock.json';

    public const string LOCKFILE_PNPM = 'pnpm-lock.yaml';

    /** @var string The folder of the project, relative to its root */
    public string $sourceDirectory = '';

    /** @var string The folder in the image, below /opt; the packages lie in its `node_modules` */
    public string $targetDirectory = '';

    /** @var string One of LOCKFILE_* */
    public string $lockfileName = self::LOCKFILE_NPM;

    /** @var string|null The exact pnpm version that installs a pnpm lockfile; null with a package-lock.json */
    public ?string $pnpmVersion = null;

    /** @var string[] The files the build takes from the folder, by name: package.json, the lockfile, pnpm-workspace.yaml when there is one */
    public array $fileNames = [];

    /** One project per image folder: the target is the key ({@see SandboxImageNodeProjects::findByTargetDirectory()}) */
    public function uniqueKey(): string
    {
        return static::uniqueKeyForTargetDirectory($this->targetDirectory);
    }

    public static function uniqueKeyForTargetDirectory(string $targetDirectory): string
    {
        return self::class . '_' . $targetDirectory;
    }
}
