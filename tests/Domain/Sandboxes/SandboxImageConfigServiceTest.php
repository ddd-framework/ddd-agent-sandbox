<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Services\Sandboxes\SandboxImageConfigService;
use DDD\Infrastructure\Exceptions\BadRequestException;
use PHPUnit\Framework\TestCase;

class SandboxImageConfigServiceTest extends TestCase
{
    protected string $projectRootDirectory;

    protected function setUp(): void
    {
        $this->projectRootDirectory = sys_get_temp_dir() . '/sandbox-image-test-' . getmypid() . '-' . random_int(1, 99999);
        mkdir($this->projectRootDirectory . '/config/app/AI/Sandbox', 0777, true);
        mkdir($this->projectRootDirectory . '/resources/Sandbox/fonts', 0777, true);
        mkdir($this->projectRootDirectory . '/resources/Sandbox/bin', 0777, true);
        file_put_contents($this->projectRootDirectory . '/resources/Sandbox/fonts/Brand-Regular.ttf', 'font bytes');
        file_put_contents($this->projectRootDirectory . '/resources/Sandbox/bin/report-tool', "#!/bin/sh\necho ok\n");
    }

    protected function tearDown(): void
    {
        exec('rm -rf ' . escapeshellarg($this->projectRootDirectory));
    }

    public function testWithoutImageYamlTheModuleImageIsUsed(): void
    {
        $sandboxImageConfigService = new SandboxImageConfigService();
        self::assertNull($sandboxImageConfigService->findImageConfig($this->projectRootDirectory));
        self::assertSame(SandboxRunnerContract::CONTRACT_VERSION, $sandboxImageConfigService->buildImageTag(null));
    }

    public function testTheConfigurationRendersAPinnedDockerfileAndAStableHash(): void
    {
        file_put_contents($this->projectRootDirectory . '/config/app/AI/Sandbox/image.yaml', <<<'YAML'
base: full
apt: [fonts-firacode]
python: [reportlab==4.4.4]
npm: [pptxgenjs@4.0.1]
fonts: [resources/Sandbox/fonts/*.ttf]
files: {resources/Sandbox/bin/report-tool: /usr/local/bin/report-tool}
env: {REPORT_LOCALE: en_GB}
YAML);
        $sandboxImageConfigService = new SandboxImageConfigService();
        $sandboxImageConfig = $sandboxImageConfigService->findImageConfig($this->projectRootDirectory);
        self::assertSame(['resources/Sandbox/fonts/Brand-Regular.ttf'], $sandboxImageConfig->fontPaths);
        $dockerfile = $sandboxImageConfigService->renderDockerfile($sandboxImageConfig);
        self::assertStringContainsString('FROM ghcr.io/ddd-framework/ddd-agent-sandbox-runner:' . SandboxRunnerContract::CONTRACT_VERSION . '-full', $dockerfile);
        self::assertStringContainsString('pip install --no-cache-dir reportlab==4.4.4', $dockerfile);
        self::assertStringContainsString('COPY files/1 /usr/local/bin/report-tool', $dockerfile);
        self::assertStringContainsString('ENV REPORT_LOCALE="en_GB"', $dockerfile);
        self::assertStringContainsString($sandboxImageConfig->configHash . '" > /etc/sandbox-image-config-hash', $dockerfile);
        self::assertSame($sandboxImageConfig->configHash, $sandboxImageConfigService->findImageConfig($this->projectRootDirectory)->configHash, 'the same input gives the same hash');
        file_put_contents($this->projectRootDirectory . '/resources/Sandbox/fonts/Brand-Regular.ttf', 'other font bytes');
        self::assertNotSame($sandboxImageConfig->configHash, $sandboxImageConfigService->findImageConfig($this->projectRootDirectory)->configHash, 'a changed font changes the hash');
        $contextDirectory = $this->projectRootDirectory . '/context';
        $sandboxImageConfigService->writeBuildContext($sandboxImageConfig, $this->projectRootDirectory, $contextDirectory);
        self::assertFileExists($contextDirectory . '/Dockerfile');
        self::assertFileExists($contextDirectory . '/fonts/Brand-Regular.ttf');
        self::assertFileExists($contextDirectory . '/files/1');
    }

    public function testANodeProjectIsInstalledFromItsLockfileInAStageOfItsOwn(): void
    {
        $this->writeNodeProject();
        file_put_contents($this->projectRootDirectory . '/apps/website/.npmrc', '//registry.npmjs.org/:_authToken=secret');
        file_put_contents($this->projectRootDirectory . '/config/app/AI/Sandbox/image.yaml', "base: full\nnpm: [pptxgenjs@4.0.1]\nnodeProjects:\n  - {source: apps/website, target: /opt/website, pnpm: 11.15.1}\n");
        $sandboxImageConfigService = new SandboxImageConfigService();
        $sandboxImageConfig = $sandboxImageConfigService->findImageConfig($this->projectRootDirectory);
        $dockerfile = $sandboxImageConfigService->renderDockerfile($sandboxImageConfig);
        [$nodeStage, $imageStage] = explode('FROM ' . SandboxImageConfigService::BASE_IMAGE, $dockerfile);
        self::assertStringContainsString('FROM ' . SandboxImageConfigService::NODE_BUILD_IMAGE . ' AS node-packages', $nodeStage);
        self::assertStringContainsString('npx --yes pnpm@11.15.1 install --frozen-lockfile --ignore-scripts', $nodeStage);
        self::assertStringContainsString('npm install -g --prefix /opt/npm-packages --ignore-scripts', $nodeStage);
        self::assertStringContainsString('COPY --from=node-packages /opt/website /opt/website', $imageStage);
        self::assertStringContainsString('ENV NODE_PATH=/opt/npm-packages/lib/node_modules', $imageStage, 'the libraries of npm are found by require()');
        self::assertSame('/opt/website', $sandboxImageConfig->nodeProjects->findByTargetDirectory('/opt/website')?->targetDirectory);
        self::assertDoesNotMatchRegularExpression('/^RUN (npm|npx|pnpm) /m', $imageStage, 'the runner image has no package manager');
        $contextDirectory = $this->projectRootDirectory . '/context';
        $sandboxImageConfigService->writeBuildContext($sandboxImageConfig, $this->projectRootDirectory, $contextDirectory);
        self::assertSame(['.', '..', 'package.json', 'pnpm-lock.yaml', 'pnpm-workspace.yaml'], scandir($contextDirectory . '/node-projects/1'), 'never the .npmrc');
        file_put_contents($this->projectRootDirectory . '/apps/website/pnpm-lock.yaml', "lockfileVersion: '9.0'\n# changed\n");
        self::assertNotSame($sandboxImageConfig->configHash, $sandboxImageConfigService->findImageConfig($this->projectRootDirectory)->configHash, 'a changed lockfile changes the hash');
    }

    public function testTheNodeStageIsTheOneOfTheRunnerImage(): void
    {
        self::assertStringContainsString('FROM ' . SandboxImageConfigService::NODE_BUILD_IMAGE . ' AS node-deps', (string)file_get_contents(dirname(__DIR__, 3) . '/runner/Dockerfile'));
    }

    protected function writeNodeProject(): void
    {
        mkdir($this->projectRootDirectory . '/apps/website', 0777, true);
        foreach (['package.json' => '{}', 'pnpm-lock.yaml' => "lockfileVersion: '9.0'\n", 'pnpm-workspace.yaml' => "allowBuilds: {}\n"] as $fileName => $content) {
            file_put_contents($this->projectRootDirectory . '/apps/website/' . $fileName, $content);
        }
    }

    /**
     * @dataProvider provideInvalidConfigurations
     */
    public function testInvalidConfigurationsAreRefused(string $imageYaml): void
    {
        $this->writeNodeProject();
        file_put_contents($this->projectRootDirectory . '/config/app/AI/Sandbox/image.yaml', $imageYaml);
        $this->expectException(BadRequestException::class);
        (new SandboxImageConfigService())->findImageConfig($this->projectRootDirectory);
    }

    /**
     * @return string[][]
     */
    public static function provideInvalidConfigurations(): array
    {
        return [
            'loose python pin' => ['python: [reportlab>=4]'],
            'npm on base' => ['npm: [pptxgenjs@4.0.1]'],
            'unknown key' => ['packages: [x]'],
            'file outside the project' => ['files: {../secret: /x}'],
            'target in the workspace' => ['files: {resources/Sandbox/bin/report-tool: /workspace/x}'],
            'shell in an apt name' => ['apt: ["curl; rm -rf /"]'],
            'node project on base' => ['nodeProjects: [{source: apps/website, target: /opt/website, pnpm: 11.15.1}]'],
            'node project outside the project' => ["base: full\nnodeProjects: [{source: ../website, target: /opt/website, pnpm: 11.15.1}]"],
            'node project without its lockfile' => ["base: full\nnodeProjects: [{source: apps/website, target: /opt/website}]"],
            'node project over the toolkit' => ["base: full\nnodeProjects: [{source: apps/website, target: /opt/node, pnpm: 11.15.1}]"],
            'node project in the workspace' => ["base: full\nnodeProjects: [{source: apps/website, target: /workspace/x, pnpm: 11.15.1}]"],
            'two node projects in one folder' => ["base: full\nnodeProjects: [{source: apps/website, target: /opt/website, pnpm: 11.15.1}, {source: apps/website, target: /opt/website, pnpm: 11.15.1}]"],
            'loose pnpm version' => ["base: full\nnodeProjects: [{source: apps/website, target: /opt/website, pnpm: ^11}]"],
            'unknown base' => ['base: huge'],
        ];
    }
}
