<?php

declare(strict_types=1);

namespace DDD\Presentation\Mcp\Client\Sandbox\Dtos;

use DDD\Presentation\Base\Dtos\RequestDto;
use DDD\Presentation\Base\OpenApi\Attributes\Parameter;

/** A command for the workspace shell, or the state of a background job. */
class ShellRequestDto extends RequestDto
{
    /** @var string|null The bash command (required unless jobId), run in /workspace or the cwd of the last command */
    #[Parameter(in: Parameter::BODY, required: false)]
    public ?string $command = null;

    /** @var int|null Seconds before the command is killed. Leave it out for long work: a command still running after 30 seconds moves to the background by itself with a limit of 600 s (give more only when it needs more, at most 1800). Where nothing moves to the background (a sub-agent): default 60, at most 180 */
    #[Parameter(in: Parameter::BODY, required: false)]
    public ?int $timeoutSeconds = null;

    /** @var bool|null true = you expect a long run: the answer comes after a few seconds while the command runs on in the background */
    #[Parameter(in: Parameter::BODY, required: false)]
    public ?bool $background = null;

    /** @var string|null A command that runs in the background: its job number (`12` for job #12) or the jobId of an answer. Answers its state (no command); the end of a background job is notified by itself, so never use it to poll */
    #[Parameter(in: Parameter::BODY, required: false)]
    public ?string $jobId = null;

    /** @var bool|null With jobId: kill the job */
    #[Parameter(in: Parameter::BODY, required: false)]
    public ?bool $killJob = null;
}
