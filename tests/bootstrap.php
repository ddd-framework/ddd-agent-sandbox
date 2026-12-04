<?php

declare(strict_types=1);

/**
 * Framework objects (value objects, entities) assume a booted kernel: DefaultObject's lazy-load reflection reaches for
 * the container. The suite installs a minimal container that answers a service by instantiating the requested class.
 */

use Symfony\Component\DependencyInjection\Container;
use Symfony\Component\DependencyInjection\ParameterBag\ParameterBag;

// the package's own vendor in CI; inside a host's vendor/ (built in place) the host's autoloader plus the test namespace
if (is_file(__DIR__ . '/../vendor/autoload.php')) {
    /** @var Composer\Autoload\ClassLoader $classLoader */
    $classLoader = require __DIR__ . '/../vendor/autoload.php';
} else {
    /** @var Composer\Autoload\ClassLoader $hostClassLoader */
    $hostClassLoader = require __DIR__ . '/../../../autoload.php';
    $hostClassLoader->addPsr4('DDD\\Tests\\AgentSandbox\\', __DIR__ . '/');
    // the package's suite tests the package: the host's same-path overrides (`App\…`) must not replace its classes
    $hostClassLoader->setPsr4('App\\', []);
    $classMapProperty = new ReflectionProperty($hostClassLoader, 'classMap');
    $classMapProperty->setValue($hostClassLoader, array_filter(
        $classMapProperty->getValue($hostClassLoader),
        static fn(string $className): bool => !str_starts_with($className, 'App\\'),
        ARRAY_FILTER_USE_KEY
    ));
    $classLoader = $hostClassLoader;
}

// a front controller defines these; Core's cache settings resolve `%APP_PREFIX%` and `%APP_ROOT_DIR%` with them
if (!defined('APP_PREFIX')) {
    define('APP_PREFIX', 'ddd_agent_sandbox_test');
}
if (!defined('APP_ROOT_DIR')) {
    define('APP_ROOT_DIR', dirname(__DIR__));
}

// inside a host (a pod's environment) the host's cache settings must not reach the suite: it uses Core's defaults
foreach (array_keys(array_merge($_ENV, $_SERVER, getenv())) as $environmentVariableName) {
    if (is_string($environmentVariableName) && str_starts_with($environmentVariableName, 'CACHE_')) {
        unset($_ENV[$environmentVariableName], $_SERVER[$environmentVariableName]);
        putenv($environmentVariableName);
    }
}

// the database suite (tests/Integration) boots a real kernel on the throwaway databases of ddd-agents instead
if (in_array(getenv('DDD_AGENTS_TEST_DRIVER'), ['pdo_mysql', 'pdo_pgsql'], true)) {
    require __DIR__ . '/Integration/bootstrap.php';
    return;
}

// entities with lazy relations read the application's default repository type (the drive tests build such entities)
if (getenv('LAZYLOAD_DEFAULT_REPO_TYPE') === false) {
    putenv('LAZYLOAD_DEFAULT_REPO_TYPE=DB');
    $_ENV['LAZYLOAD_DEFAULT_REPO_TYPE'] = 'DB';
}

class AgentSandboxTestContainer extends Container
{
    /** @var object[] Instances by class */
    protected array $testInstances = [];

    public function get(string $id, int $invalidBehavior = self::EXCEPTION_ON_INVALID_REFERENCE): ?object
    {
        if ($id === 'kernel') {
            return new class {
                public function getKernelPrefix(): string
                {
                    return '';
                }
            };
        }
        if ($id === 'logger') {
            return new Psr\Log\NullLogger();
        }
        if (!isset($this->testInstances[$id])) {
            if (!class_exists($id)) {
                return null;
            }
            $reflectionClass = new ReflectionClass($id);
            $this->testInstances[$id] = $reflectionClass->getConstructor()
            && $reflectionClass->getConstructor()->getNumberOfRequiredParameters() > 0
                ? $reflectionClass->newInstanceWithoutConstructor()
                : new $id();
        }
        return $this->testInstances[$id];
    }

    public function has(string $id): bool
    {
        return class_exists($id) || parent::has($id);
    }
}

$testCacheDirectory = sys_get_temp_dir() . '/ddd_agent_sandbox_phpunit_cache';
@mkdir($testCacheDirectory, 0777, true);
@touch($testCacheDirectory . '/service_class_map.php');

(new ReflectionProperty(DDD\DDDBundle::class, 'defaultContainer'))->setValue(null, new AgentSandboxTestContainer(new ParameterBag([
    'kernel.cache_dir' => $testCacheDirectory,
    'kernel.project_dir' => dirname(__DIR__),
    'kernel.environment' => 'test',
])));
