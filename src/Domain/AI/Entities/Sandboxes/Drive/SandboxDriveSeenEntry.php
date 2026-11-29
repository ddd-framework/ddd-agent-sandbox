<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes\Drive;

use DDD\Domain\Base\Entities\ValueObject;

/**
 * What the seen state of a drive workspace keeps of one path of the runner's status: the signature of its change and
 * the facts a later call needs to say what was at the path before it (kind, sha256, size, the path it was moved from,
 * the base version, the node). An entry of the earlier cache form holds the signature alone ({@see hasFacts()}).
 *
 * The seen state lives in the session's cache in its cached form ({@see toCachedForm()}, {@see fromCachedForm()}).
 *
 * @phpstan-consistent-constructor
 */
class SandboxDriveSeenEntry extends ValueObject
{
    /** The path in the workspace. */
    public string $path = '';

    /** The signature of the status change. */
    public string $signature = '';

    /** The kind of the status change (`added`, `modified`, `deleted`, `renamed`); null for the earlier cache form. */
    public ?string $kind = null;

    /** The lowercase sha256 of the content; '' when the status named none. */
    public string $sha256 = '';

    /** The size in bytes; null for the earlier cache form. */
    public ?int $size = null;

    /** The path the entry was moved from; '' when it was not moved. */
    public string $from = '';

    /** The base version of the path; 0 when it has none. */
    public int $baseVersionId = 0;

    /** The drive node of the path; 0 when it has none. */
    public int $nodeId = 0;

    /**
     * The entry of one status change of the runner.
     *
     * @param string $path
     * @param string $signature
     * @param array<string, mixed> $statusChange
     * @return static
     */
    public static function fromStatusChange(string $path, string $signature, array $statusChange): static
    {
        $sandboxDriveSeenEntry = new static();
        $sandboxDriveSeenEntry->path = $path;
        $sandboxDriveSeenEntry->signature = $signature;
        $sandboxDriveSeenEntry->kind = (string)($statusChange['kind'] ?? '');
        $sandboxDriveSeenEntry->sha256 = strtolower((string)($statusChange['sha256'] ?? ''));
        $sandboxDriveSeenEntry->size = (int)($statusChange['size'] ?? 0);
        $sandboxDriveSeenEntry->from = (string)($statusChange['from'] ?? '');
        $sandboxDriveSeenEntry->baseVersionId = (int)($statusChange['baseVersionId'] ?? 0);
        $sandboxDriveSeenEntry->nodeId = (int)($statusChange['nodeId'] ?? 0);
        return $sandboxDriveSeenEntry;
    }

    /**
     * The entry as the cache holds it: a keyed record, or the signature alone (the earlier cache form).
     *
     * @param string $path
     * @param mixed $cachedEntry
     * @return static
     */
    public static function fromCachedForm(string $path, mixed $cachedEntry): static
    {
        $sandboxDriveSeenEntry = new static();
        $sandboxDriveSeenEntry->path = $path;
        if (!is_array($cachedEntry)) {
            $sandboxDriveSeenEntry->signature = (string)$cachedEntry;
            return $sandboxDriveSeenEntry;
        }
        $sandboxDriveSeenEntry->signature = (string)($cachedEntry['signature'] ?? '');
        $sandboxDriveSeenEntry->kind = isset($cachedEntry['kind']) ? (string)$cachedEntry['kind'] : null;
        $sandboxDriveSeenEntry->sha256 = (string)($cachedEntry['sha256'] ?? '');
        $sandboxDriveSeenEntry->size = isset($cachedEntry['size']) ? (int)$cachedEntry['size'] : null;
        $sandboxDriveSeenEntry->from = (string)($cachedEntry['from'] ?? '');
        $sandboxDriveSeenEntry->baseVersionId = (int)($cachedEntry['baseVersionId'] ?? 0);
        $sandboxDriveSeenEntry->nodeId = (int)($cachedEntry['nodeId'] ?? 0);
        return $sandboxDriveSeenEntry;
    }

    /**
     * The record the cache keeps of the entry (scalars only).
     *
     * @return array<string, string|int>
     */
    public function toCachedForm(): array
    {
        if ($this->kind === null) {
            return ['signature' => $this->signature];
        }
        return [
            'signature' => $this->signature,
            'kind' => $this->kind,
            'sha256' => $this->sha256,
            'size' => (int)$this->size,
            'from' => $this->from,
            'baseVersionId' => $this->baseVersionId,
            'nodeId' => $this->nodeId,
        ];
    }

    /** True when the entry holds content facts (not the earlier cache form). */
    public function hasFacts(): bool
    {
        return $this->kind !== null;
    }

    /** The sha256 seen; null when none was seen. */
    public function findSha256(): ?string
    {
        return $this->sha256 !== '' ? $this->sha256 : null;
    }

    /**
     * @param string $path
     * @return string
     */
    public static function uniqueKeyForPath(string $path): string
    {
        return self::uniqueKeyStatic(md5($path));
    }

    public function uniqueKey(): string
    {
        return static::uniqueKeyForPath($this->path);
    }
}
