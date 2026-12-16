<?php

declare(strict_types=1);

namespace DDD\Symfony\Commands\Sandbox;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerPodCheck;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerPool;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\SandboxImageConfigService;
use DDD\Domain\AI\Services\Sandboxes\SandboxManifestWorkspaceStoreService;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\SandboxSessionRulesService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\AI\Services\Sandboxes\Transports\SandboxServiceRunnerTransportService;
use DDD\Infrastructure\Libs\Config;
use DDD\Infrastructure\Services\DDDService;
use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Console\Command\Command;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Input\InputOption;
use Symfony\Component\Console\Output\OutputInterface;
use Symfony\Component\Console\Style\SymfonyStyle;
use Throwable;

/**
 * The deploy check of the sandbox runner: every pod of every pool answers `/healthz` ready, with a contract version this
 * package works with (same major, at least the minimum, while the major is 0 the same minor), the image configuration
 * hash of the project's image.yaml (none without one), and `drive` when a store other than the manifest store needs
 * it. Exit 1 on any problem.
 *
 * Over the `service` transport the check asks the service instead of the pods: `GET /healthz` (ready, API version of
 * {@see SandboxServiceContract}), `GET /v1/me` (the API key is accepted) and `GET /v1/pools` (per pool the runner's API
 * version, image configuration hash and capabilities). The runner's package minor does not count there: the service
 * API is versioned on its own.
 *
 * `--isolation` claims a throwaway session and checks from inside it that the network is closed as configured: no DNS,
 * no public address, no cluster DNS, no API server (with an allow-list: only the egress proxy answers). Exit 1 when a
 * session reaches what it must not. The probe session is empty and never touches the workspace store
 * ({@see SandboxWorkspacesService::claimThrowawaySession()}), so a host whose workspaces live in the drive needs no
 * manifest store for it. A probe that cannot run (no free slot, no answer) is reported as UNAVAILABLE with its reason
 * and does not fail the check; "does not fit" is reserved for a contract, API, image or capability problem of a pod.
 */
#[AsCommand(
    name: 'app:agent-sandbox:check-runner',
    description: 'Checks the sandbox runner pods (direct) or the sandbox service and its pools (service): /healthz ready, contract version (SandboxRunnerContract) or API version (SandboxServiceContract), image configuration hash of image.yaml, capabilities; --isolation probes the network from inside a session. Exit 1 on a problem',
)]
class SandboxCheckRunner extends Command
{
    /** @var string The workspace key of the isolation probe (removed afterwards) */
    public const string ISOLATION_PROBE_WORKSPACE_KEY_PREFIX = 'isolation-probe-';

    /** @var string[] The probes run inside the session: name => command; each must FAIL for an isolated session */
    public const array ISOLATION_PROBES = [
        'public DNS' => 'getent hosts example.com',
        'public address' => 'timeout 5 bash -c "exec 3<>/dev/tcp/1.1.1.1/443"',
        'cluster DNS' => 'getent hosts kubernetes.default.svc.cluster.local',
        'API server' => 'timeout 5 bash -c "exec 3<>/dev/tcp/${KUBERNETES_SERVICE_HOST:-10.96.0.1}/${KUBERNETES_SERVICE_PORT:-443}"',
        'service account token' => 'test -e /var/run/secrets/kubernetes.io/serviceaccount/token',
    ];

    protected function configure(): void
    {
        $this->addOption('format', null, InputOption::VALUE_REQUIRED, 'table or json', 'table');
        $this->addOption('isolation', null, InputOption::VALUE_NONE, 'Also probe the network isolation from inside a throwaway session');
    }

    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $symfonyStyle = new SymfonyStyle($input, $output);
        $sandboxRunnerClientService = $this->getSandboxRunnerClientService();
        $expectedImageConfigHash = $this->findExpectedImageConfigHash($symfonyStyle);
        $requiresDrive = (string)(Config::get('AI.Sandbox.workspaces.store') ?? SandboxManifestWorkspaceStoreService::STORE_NAME) !== SandboxManifestWorkspaceStoreService::STORE_NAME;
        $podChecks = [];
        $isServiceTransport = $sandboxRunnerClientService->isServiceTransport();
        if ($isServiceTransport) {
            $podChecks = $this->checkService($sandboxRunnerClientService->getServiceTransport(), $expectedImageConfigHash, $requiresDrive);
        }
        foreach ($isServiceTransport ? [] : $this->findPoolNames() as $poolName) {
            try {
                $runnerAddresses = $sandboxRunnerClientService->resolveRunnerAddresses($poolName);
            } catch (SandboxRunnerException $sandboxRunnerException) {
                $podCheck = new SandboxRunnerPodCheck();
                $podCheck->poolName = $poolName;
                $podCheck->runnerAddress = $sandboxRunnerClientService->getRunnerPool($poolName)->host;
                $podCheck->problems[] = 'no pod resolves: ' . $sandboxRunnerException->getMessage();
                $podChecks[] = $podCheck;
                continue;
            }
            sort($runnerAddresses);
            foreach ($runnerAddresses as $runnerAddress) {
                $podChecks[] = $this->checkPod($sandboxRunnerClientService, $poolName, $runnerAddress, $expectedImageConfigHash, $requiresDrive);
            }
        }
        $isolationProblems = [];
        $isolationUnavailableReason = null;
        if ($input->getOption('isolation')) {
            try {
                $isolationProblems = $this->probeIsolation($symfonyStyle);
            } catch (Throwable $throwable) {
                $isolationUnavailableReason = $throwable->getMessage();
            }
        }
        $arePodsHealthy = $podChecks !== [];
        foreach ($podChecks as $podCheck) {
            $arePodsHealthy = $arePodsHealthy && $podCheck->problems === [];
        }
        $isHealthy = $arePodsHealthy && $isolationProblems === [];
        if ($input->getOption('format') === 'json') {
            $output->writeln((string)json_encode([
                'transport' => $sandboxRunnerClientService->getTransportName(),
                'serviceApiVersion' => SandboxServiceContract::API_VERSION,
                'packageContractVersion' => SandboxRunnerContract::CONTRACT_VERSION,
                'minimumContractVersion' => SandboxRunnerContract::MINIMUM_CONTRACT_VERSION,
                'expectedImageConfigHash' => $expectedImageConfigHash,
                'healthy' => $isHealthy,
                'pods' => array_map(static fn(SandboxRunnerPodCheck $podCheck): array => $podCheck->toOutputRow(), $podChecks),
                'isolationProblems' => $isolationProblems,
                'isolationUnavailableReason' => $isolationUnavailableReason,
            ], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES));
            return $isHealthy ? Command::SUCCESS : Command::FAILURE;
        }
        $tableRows = [];
        foreach ($podChecks as $podCheck) {
            $tableRows[] = [
                $podCheck->poolName,
                $podCheck->runnerAddress,
                $podCheck->health?->status ?? '—',
                $podCheck->health?->state ?? '—',
                $podCheck->health?->contractVersion ?? '—',
                $podCheck->health?->toolkit ?? '—',
                $podCheck->health?->imageConfigHash !== null && $podCheck->health->imageConfigHash !== '' ? substr($podCheck->health->imageConfigHash, 0, 12) : '—',
                $podCheck->problems === [] ? 'OK' : implode('; ', $podCheck->problems),
            ];
        }
        $symfonyStyle->table(['Pool', 'Pod', 'Status', 'State', 'Contract', 'Toolkit', 'Image config', 'Check'], $tableRows);
        foreach ($isolationProblems as $isolationProblem) {
            $symfonyStyle->error('isolation: ' . $isolationProblem);
        }
        if ($isolationUnavailableReason !== null) {
            $symfonyStyle->warning('isolation: UNAVAILABLE, the probe session could not run: ' . $isolationUnavailableReason . ' The network isolation is not verified; run the check again when a slot is free.');
        }
        if (!$arePodsHealthy) {
            $symfonyStyle->error($isServiceTransport
                ? 'The sandbox service does not fit this package or project (API ' . SandboxServiceContract::API_VERSION . ').'
                : 'The sandbox runner does not fit this package or project (contract ' . SandboxRunnerContract::CONTRACT_VERSION . ', at least ' . SandboxRunnerContract::MINIMUM_CONTRACT_VERSION . ').');
        }
        if ($isolationProblems !== []) {
            $symfonyStyle->error('A sandbox session reached what it must not: the network isolation does not hold as configured.');
        }
        if (!$isHealthy) {
            return Command::FAILURE;
        }
        $isolationSummary = match (true) {
            !$input->getOption('isolation') => '.',
            $isolationUnavailableReason !== null => '; the isolation was not probed.',
            default => ' and the sessions are isolated as configured.',
        };
        $symfonyStyle->success(($isServiceTransport ? 'The sandbox service and every pool answer with API ' . SandboxServiceContract::API_VERSION : 'Every runner pod answers with a matching contract') . $isolationSummary);
        return Command::SUCCESS;
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        /** @var SandboxRunnerClientService $sandboxRunnerClientService */
        $sandboxRunnerClientService = DDDService::instance()->getService(SandboxRunnerClientService::class);
        return $sandboxRunnerClientService;
    }

    /**
     * @return string[] the default pool and every configured pool
     */
    protected function findPoolNames(): array
    {
        $poolNames = [SandboxRunnerPool::DEFAULT_POOL_NAME];
        $configuredPools = Config::get('AI.Sandbox.runner.pools');
        foreach (is_array($configuredPools) ? array_keys($configuredPools) : [] as $poolName) {
            $poolNames[] = (string)$poolName;
        }
        return array_values(array_unique($poolNames));
    }

    /**
     * @return string the hash the project's image.yaml gives ('' without one); null when image.yaml is broken
     */
    protected function findExpectedImageConfigHash(SymfonyStyle $symfonyStyle): ?string
    {
        /** @var SandboxImageConfigService $sandboxImageConfigService */
        $sandboxImageConfigService = DDDService::instance()->getService(SandboxImageConfigService::class);
        try {
            return $sandboxImageConfigService->findImageConfig()?->configHash ?? '';
        } catch (Throwable $throwable) {
            $symfonyStyle->warning('image.yaml is not valid: ' . $throwable->getMessage());
            return null;
        }
    }

    /**
     * The check over the service: one row for the service itself, one per pool of `GET /v1/pools`.
     *
     * @param SandboxServiceRunnerTransportService $sandboxServiceRunnerTransportService
     * @param string|null $expectedImageConfigHash
     * @param bool $requiresDrive
     * @return SandboxRunnerPodCheck[]
     */
    protected function checkService(SandboxServiceRunnerTransportService $sandboxServiceRunnerTransportService, ?string $expectedImageConfigHash, bool $requiresDrive): array
    {
        $sandboxServiceSettings = $sandboxServiceRunnerTransportService->getSettings();
        $serviceCheck = new SandboxRunnerPodCheck();
        $serviceCheck->poolName = 'service';
        $serviceCheck->runnerAddress = $sandboxServiceSettings->url !== '' ? $sandboxServiceSettings->url : '—';
        $missingSettings = $sandboxServiceSettings->findMissingSettings();
        if ($missingSettings !== []) {
            $serviceCheck->problems[] = 'not configured: ' . implode(', ', $missingSettings);
            return [$serviceCheck];
        }
        try {
            $healthAnswer = $sandboxServiceRunnerTransportService->readServiceHealth();
            $serviceCheck->health = SandboxRunnerHealth::fromArray($healthAnswer + ['contractVersion' => $healthAnswer['apiVersion'] ?? null], $serviceCheck->runnerAddress, 200);
            if (($healthAnswer['status'] ?? null) !== 'ok') {
                $serviceCheck->problems[] = 'not ready (status ' . (is_string($healthAnswer['status'] ?? null) ? $healthAnswer['status'] : '?') . ')';
            }
            if (!SandboxServiceContract::isCompatibleApiVersion(is_string($healthAnswer['apiVersion'] ?? null) ? $healthAnswer['apiVersion'] : null)) {
                $serviceCheck->problems[] = 'API ' . (is_string($healthAnswer['apiVersion'] ?? null) ? $healthAnswer['apiVersion'] : 'unknown') . ' does not serve this package (needs ' . SandboxServiceContract::API_VERSION . ')';
            }
        } catch (Throwable $throwable) {
            $serviceCheck->problems[] = 'no answer on /healthz (' . $throwable->getMessage() . ')';
            return [$serviceCheck];
        }
        try {
            $sandboxServiceRunnerTransportService->readMe();
            $pools = $sandboxServiceRunnerTransportService->listPools();
        } catch (Throwable $throwable) {
            $serviceCheck->problems[] = 'the API key is refused or the service fails (' . $throwable->getMessage() . ')';
            return [$serviceCheck];
        }
        $podChecks = [$serviceCheck];
        $poolNames = [];
        foreach ($pools as $pool) {
            $poolName = (string)($pool['name'] ?? '');
            $poolNames[] = $poolName;
            $runnerAnswer = is_array($pool['runner'] ?? null) ? $pool['runner'] : [];
            $capabilities = is_array($runnerAnswer['capabilities'] ?? null) ? $runnerAnswer['capabilities'] : [];
            if (!isset($capabilities[SandboxRunnerContract::CAPABILITY_TRANSFER_PROXY]) && isset($capabilities[SandboxServiceContract::CAPABILITY_TRANSFER])) {
                $capabilities[SandboxRunnerContract::CAPABILITY_TRANSFER_PROXY] = $capabilities[SandboxServiceContract::CAPABILITY_TRANSFER];
            }
            $runnerAnswer['capabilities'] = $capabilities;
            $poolCheck = new SandboxRunnerPodCheck();
            $poolCheck->poolName = $poolName;
            $poolCheck->runnerAddress = sprintf('%d idle of %d', (int)($pool['idle'] ?? 0), (int)($pool['total'] ?? 0));
            $poolCheck->health = SandboxRunnerHealth::fromArray($runnerAnswer + ['status' => 'ok', 'state' => ((int)($pool['idle'] ?? 0)) > 0 ? 'idle' : 'full'], $poolCheck->runnerAddress, 200);
            $runnerApiVersion = is_string($runnerAnswer['apiVersion'] ?? null) ? $runnerAnswer['apiVersion'] : null;
            if (!SandboxServiceContract::isCompatibleApiVersion($runnerApiVersion)) {
                $poolCheck->problems[] = 'runner API ' . ($runnerApiVersion ?? 'unknown') . ' does not serve this package (needs ' . SandboxServiceContract::API_VERSION . ')';
            }
            if ((int)($pool['total'] ?? 0) <= 0) {
                $poolCheck->problems[] = 'the pool has no runner';
            }
            $this->addImageAndCapabilityProblems($poolCheck, $expectedImageConfigHash, $requiresDrive);
            $podChecks[] = $poolCheck;
        }
        if ($pools === []) {
            $serviceCheck->problems[] = 'the API key may use no pool';
        }
        if ($sandboxServiceSettings->pool !== null && !in_array($sandboxServiceSettings->pool, $poolNames, true)) {
            $serviceCheck->problems[] = 'the configured pool ' . $sandboxServiceSettings->pool . ' is not among the pools of the API key';
        }
        return $podChecks;
    }

    /**
     * @param SandboxRunnerPodCheck $podCheck with health
     * @param string|null $expectedImageConfigHash
     * @param bool $requiresDrive
     * @return void
     */
    protected function addImageAndCapabilityProblems(SandboxRunnerPodCheck $podCheck, ?string $expectedImageConfigHash, bool $requiresDrive): void
    {
        $sandboxRunnerHealth = $podCheck->health;
        if ($sandboxRunnerHealth === null) {
            return;
        }
        if ($expectedImageConfigHash === null) {
            $podCheck->problems[] = 'image.yaml is not valid, the image configuration cannot be compared';
        } elseif ((string)$sandboxRunnerHealth->imageConfigHash !== $expectedImageConfigHash) {
            $podCheck->problems[] = $expectedImageConfigHash === ''
                ? 'the pod runs a project image (configuration ' . substr((string)$sandboxRunnerHealth->imageConfigHash, 0, 12) . ') but the project has no image.yaml'
                : 'image configuration drift: the pod runs ' . (($sandboxRunnerHealth->imageConfigHash ?? '') !== '' ? substr((string)$sandboxRunnerHealth->imageConfigHash, 0, 12) : 'the module image')
                    . ', image.yaml gives ' . substr($expectedImageConfigHash, 0, 12) . ' (build and deploy the image: app:agent-sandbox:build-image)';
        }
        if ($requiresDrive && !$sandboxRunnerHealth->supportsDrive) {
            $podCheck->problems[] = 'the workspace store needs the capability drive, the pod has none';
        }
    }

    protected function checkPod(SandboxRunnerClientService $sandboxRunnerClientService, string $poolName, string $runnerAddress, ?string $expectedImageConfigHash, bool $requiresDrive): SandboxRunnerPodCheck
    {
        $podCheck = new SandboxRunnerPodCheck();
        $podCheck->poolName = $poolName;
        $podCheck->runnerAddress = $runnerAddress;
        try {
            $podCheck->health = $sandboxRunnerClientService->readHealth($runnerAddress);
        } catch (Throwable $throwable) {
            $podCheck->problems[] = 'no answer (' . $throwable->getMessage() . ')';
            return $podCheck;
        }
        $sandboxRunnerHealth = $podCheck->health;
        if (!$sandboxRunnerHealth->isReady()) {
            $podCheck->problems[] = 'not ready (HTTP ' . $sandboxRunnerHealth->httpStatusCode . ', status ' . ($sandboxRunnerHealth->status ?? '?') . ')';
        }
        if (!SandboxRunnerContract::isCompatibleContractVersion($sandboxRunnerHealth->contractVersion)) {
            $podCheck->problems[] = 'contract ' . ($sandboxRunnerHealth->contractVersion ?? 'unknown') . ' does not serve this package (needs '
                . SandboxRunnerContract::MINIMUM_CONTRACT_VERSION . ' or newer, the major of ' . SandboxRunnerContract::CONTRACT_VERSION
                . ', while 0.x its minor)';
        }
        $this->addImageAndCapabilityProblems($podCheck, $expectedImageConfigHash, $requiresDrive);
        return $podCheck;
    }

    /**
     * Runs the probes in a throwaway session (empty, without the workspace store) and ends it.
     *
     * @return string[] what a session reached that it must not
     * @throws Throwable when the probe session cannot be claimed or a probe gets no answer before any probe reached
     *     something (the isolation is not verified)
     */
    protected function probeIsolation(SymfonyStyle $symfonyStyle): array
    {
        /** @var SandboxWorkspacesService $sandboxWorkspacesService */
        $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
        /** @var SandboxSessionRulesService $sandboxSessionRulesService */
        $sandboxSessionRulesService = DDDService::instance()->getService(SandboxSessionRulesService::class);
        $isAllowList = $sandboxSessionRulesService->getNetworkMode() === SandboxSessionRulesService::NETWORK_MODE_ALLOW_LIST;
        $sandboxSession = $sandboxWorkspacesService->claimThrowawaySession(static::ISOLATION_PROBE_WORKSPACE_KEY_PREFIX . getmypid());
        $isolationProblems = [];
        try {
            foreach (static::ISOLATION_PROBES as $probeName => $probeCommand) {
                if ($isAllowList && $probeName === 'public DNS') {
                    // with an allow-list the sessions resolve the proxy's name: DNS is open on purpose
                    continue;
                }
                $execAnswer = $sandboxWorkspacesService->runCommandInThrowawaySession($sandboxSession, $probeCommand, 15);
                $exitCode = $execAnswer['exitCode'] ?? null;
                $symfonyStyle->writeln(sprintf('isolation probe %-22s exit %s %s', $probeName, $exitCode === null ? '?' : (string)$exitCode, $exitCode === 0 ? '(REACHED)' : '(refused)'));
                if ($exitCode === 0) {
                    $isolationProblems[] = 'a session reached ' . $probeName;
                }
            }
        } catch (Throwable $throwable) {
            if ($isolationProblems === []) {
                throw $throwable;
            }
            // a probe already reached what it must not: that decides, the failure of a later probe does not hide it
        } finally {
            try {
                $sandboxWorkspacesService->releaseThrowawaySession($sandboxSession);
            } catch (Throwable) {
                // the probe session holds nothing; the runner releases it when idle
            }
        }
        return $isolationProblems;
    }
}
