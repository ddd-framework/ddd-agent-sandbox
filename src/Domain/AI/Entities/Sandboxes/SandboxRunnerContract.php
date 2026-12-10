<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * The HTTP contract between this package and the sandbox runner (image `ghcr.io/ddd-framework/ddd-agent-sandbox-runner`,
 * source `runner/` of the module's repository). The runner reports its contract version in `GET /healthz`; it is the
 * runner's package version, released with the same tag as this package.
 *
 * Compatibility: from 1.0 on, the same MAJOR as {@see CONTRACT_VERSION} and at least {@see MINIMUM_CONTRACT_VERSION} (a
 * minor only adds); while the major is 0, the same major and MINOR as {@see CONTRACT_VERSION} (a 0.x minor may break the
 * contract) and at least the minimum. A 1.x package also accepts a runner of the 0.x minor of
 * {@see MINIMUM_CONTRACT_VERSION} (0.8.x): the 1.0 line renamed only the host's env variables, the runner protocol is the
 * one of 0.8, so a runner rollout may follow the package. Deploy the runner first, then the PHP release that reads a new
 * field.
 */
class SandboxRunnerContract
{
    /** @var string The contract this package release speaks (= the package version without a prerelease suffix; between
     * releases the version being built, which composer.json gets at the release) */
    public const string CONTRACT_VERSION = '1.0.0';

    /** @var string The lowest runner contract this package works with (a 1.x package: also the runners of this 0.x minor) */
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
     * the same major as the package's contract; while the package's major is 0, the same major and minor.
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
            // from 1.0 on the major is the contract: a minor only adds; the 0.x minor of the minimum speaks the same protocol
            [$minimumMajor, $minimumMinor] = array_map('intval', explode('.', static::MINIMUM_CONTRACT_VERSION));
            return $runnerMajor === $contractMajor || ($runnerMajor === $minimumMajor && $runnerMinor === $minimumMinor);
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
