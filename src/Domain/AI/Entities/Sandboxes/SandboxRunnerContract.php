<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * The HTTP contract between this package and the sandbox runner (image `ghcr.io/ddd-framework/ddd-agent-sandbox-runner`,
 * source `runner/` of the module's repository). The runner reports its contract version in `GET /healthz`; it is the
 * runner's package version, released with the same tag as this package.
 *
 * Compatibility: from 1.0 on, at least {@see MINIMUM_CONTRACT_VERSION} and at most the MAJOR of {@see CONTRACT_VERSION}
 * (a minor only adds; a major of the package that leaves the runner's HTTP contract as it is, as 2.0 did — it broke the
 * deployment, not this contract — keeps the minimum, so a runner of an earlier major still serves; a major that breaks
 * the contract raises the minimum to its own x.0.0); of the 0.x line only the minor of the minimum (0.8.x: the 1.0 line
 * renamed only the host's env variables, the runner protocol is the one of 0.8). While the package's major is 0, the
 * same major and MINOR as {@see CONTRACT_VERSION} (a 0.x minor may break the contract) and at least the minimum. Deploy
 * the runner first, then the PHP release that reads a new field.
 */
class SandboxRunnerContract
{
    /** @var string The contract this package release speaks (= the package version without a prerelease suffix; between
     * releases the version being built, which composer.json gets at the release) */
    public const string CONTRACT_VERSION = '2.0.0';

    /** @var string The lowest runner contract this package works with (from 1.0 on: also the runners of this 0.x minor and
     * of every major from it up to the package's; raised only when the runner's HTTP contract breaks) */
    public const string MINIMUM_CONTRACT_VERSION = '0.8.0';

    public const string ROUTE_HEALTH = '/healthz';

    /** @var string Capability: the runner speaks the drive protocol (sessions on a drive working copy) */
    public const string CAPABILITY_DRIVE = 'drive';

    /** @var string Capability: /workspace can be a FUSE mount (lazy file loading); without it files are copied */
    public const string CAPABILITY_FUSE = 'fuse';

    /** @var string Capability: object store transfers run through the transfer proxy */
    public const string CAPABILITY_TRANSFER_PROXY = 'transferProxy';

    /**
     * Whether a runner that reports `$runnerContractVersion` serves this package: at least the minimum and, from 1.0 on,
     * a major up to the package's (of the 0.x line only the minor of the minimum); while the package's major is 0, the
     * same major and minor.
     *
     * @param string|null $runnerContractVersion
     * @return bool
     */
    public static function isCompatibleContractVersion(?string $runnerContractVersion): bool
    {
        $runnerCoreVersion = static::extractCoreVersion($runnerContractVersion);
        if ($runnerCoreVersion === null) {
            return false;
        }
        if (version_compare($runnerCoreVersion, static::MINIMUM_CONTRACT_VERSION, '<')) {
            return false;
        }
        [$runnerMajor, $runnerMinor] = array_map('intval', explode('.', $runnerCoreVersion));
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', static::CONTRACT_VERSION));
        if ($contractMajor >= 1) {
            // from 1.0 on: no runner of a later major; an earlier major from the minimum on speaks the same contract (the
            // minimum is raised when it breaks); of the 0.x line only the minor of the minimum (the same protocol)
            [$minimumMajor, $minimumMinor] = array_map('intval', explode('.', static::MINIMUM_CONTRACT_VERSION));
            if ($runnerMajor > $contractMajor) {
                return false;
            }
            return $runnerMajor >= 1 || ($runnerMajor === $minimumMajor && $runnerMinor === $minimumMinor);
        }
        // 0.x: a minor may break the contract
        return $runnerMajor === $contractMajor && $runnerMinor === $contractMinor;
    }

    /**
     * `1.2.3` of `1.2.3-rc.1+build`; null when the text is no version.
     *
     * @param string|null $version
     * @return string|null
     */
    public static function extractCoreVersion(?string $version): ?string
    {
        if ($version === null || trim($version) === '') {
            return null;
        }
        $coreVersion = (string)preg_replace('/[-+].*$/', '', trim($version));
        return preg_match('/^\d+\.\d+\.\d+$/', $coreVersion) === 1 ? $coreVersion : null;
    }
}
