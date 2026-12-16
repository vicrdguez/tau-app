# Offline contract probe: ruby tools/release/probe_workflow.rb
require 'yaml'

workflow = YAML.safe_load(File.read(File.expand_path('../../.github/workflows/release.yml', __dir__)))
jobs = workflow.fetch('jobs')

def check(condition, reason)
  abort "release workflow: #{reason}" unless condition
end

def condition(job)
  job.fetch('if', '').gsub(/\s+/, '')
end

def action(job, name)
  steps = job.fetch('steps').select { |s| s.fetch('uses', '').start_with?("#{name}@") }
  check(steps.size == 1, "expected one #{name} step")
  steps.first
end

# YAML 1.1's parser calls `on` true. No PR, manual dispatch, or beta-tag trigger.
check((workflow['on'] || workflow[true]) == {
  'push' => {'branches' => ['trunk'], 'tags' => ['v[0-9]+.[0-9]+.[0-9]+']}
}, 'only pushes to trunk and stable tags may trigger')
check(workflow['permissions'] == {} && workflow['concurrency'] == {'group' => 'tau-release', 'queue' => 'max'},
      'all jobs must share one non-cancelling queue with deny-by-default permissions')
check(jobs.keys.sort == %w[android decide desktop linux_smoke publish], 'unexpected release jobs')
release = "needs.decide.outputs.status=='new'||needs.decide.outputs.status=='draft'"
gate = <<~EXPR.gsub(/\s+/, '')
  github.event_name == 'push' && github.repository == 'vicrdguez/tau-app' &&
  vars.TAU_RELEASES == 'true' && github.ref_protected &&
  github.event.deleted == false && github.event.forced == false &&
  (github.ref == 'refs/heads/trunk' || (github.ref_type == 'tag' && github.event.sender.type == 'User'))
EXPR
check(condition(jobs['decide']) == gate, 'planning must reject disabled, external, unprotected, forced, deleted and non-push events')
check(jobs['decide']['permissions'] == {'contents' => 'read', 'actions' => 'read'}, 'planner must be read-only')
check(jobs['decide']['steps'].any? { |s| s['run'] == "python3 -B -m unittest discover -s tools/release -p 'test_*.py'" },
      'planner must run offline probes before releasing')

# An unpublished re-plan or explicit producer retry must fail visibly, not
# skip all downstream jobs and report a green run. Published replans are no-ops.
def retry_error(step, predicate)
  check(condition(step) == predicate && !step.key?('env') &&
        step['run'].to_s.include?('::error::') && step['run'].to_s.lines.last&.strip == 'exit 1',
        'retry must fail with an actionable diagnostic before signing')
end

retry_error(jobs['decide']['steps'].last, "github.run_attempt!='1'&&steps.decision.outputs.status!='published'")

pins = {
  'actions/checkout' => 'd23441a48e516b6c34aea4fa41551a30e30af803',
  'DeterminateSystems/nix-installer-action' => '3138316df39ed29be04236d7ffc686fa525866aa',
  'actions/upload-artifact' => 'cf430e030ddbb5b0abf93d22962f4752f3646cd9',
  'actions/download-artifact' => '9000827ccba6bdab643e8b6fd33ac0654aef8333'
}
secret_refs = []
token_refs = []
jobs.each do |id, job|
  check(!job.key?('env') && !job.key?('continue-on-error'), "#{id} has job-wide inputs or can ignore errors")
  job.fetch('steps').each do |step|
    check(!step.key?('continue-on-error'), "#{id} can ignore a step error")
    if step['uses']
      name, sha = step['uses'].split('@')
      check(sha && pins[name] == sha, "unverified action reference #{step['uses']}")
      if name == 'actions/checkout'
        ref = id == 'decide' ? '${{ github.sha }}' : '${{ needs.decide.outputs.sha }}'
        check(step['with']['ref'] == ref && step['with']['persist-credentials'] == false, "#{id} must use exact SHA without persisting credentials")
        check(step['with']['fetch-depth'] == 0, "#{id} checkout must be full") if %w[decide publish].include?(id)
      end
    end
    step.fetch('env', {}).each do |key, value|
      secret_refs << [id, key] if value.to_s.start_with?('${{ secrets.')
      token_refs << [id, step['run'], key] if value == '${{ github.token }}'
    end
  end
end
check(token_refs == [
  ['decide', 'python3 -B tools/release/decide.py', 'GH_TOKEN'],
  ['publish', 'python3 -B tools/release/publish.py "$RUNNER_TEMP/release-assets"', 'GH_TOKEN']
], 'explicit token env must be scoped to planner and publisher commands')

%w[desktop android].each do |id|
  job = jobs.fetch(id)
  check(job['needs'] == 'decide' && condition(job) == "(#{release})&&vars.TAU_RELEASES=='true'",
        "#{id} must only start for accepted releases")
  retry_error(job['steps'].first, "github.run_attempt!='1'")
  check(job['runs-on'] == 'macos-15' && job['environment'] == "tau-#{id}" && job['permissions'] == {'contents' => 'read'},
        "#{id} requires its own protected Apple Silicon environment and no writes")
  installer = action(job, 'DeterminateSystems/nix-installer-action')
  check(installer.fetch('with')['determinate'] == false, "#{id} Nix install must not require FlakeHub login")
  flake = id == 'android' ? ' .#android' : ''
  command = "nix develop#{flake} -c bash tools/release/#{id}/build.sh \"$VERSION\" \"$VERSION_CODE\" \"$RUNNER_TEMP/#{id}-out\""
  build = job['steps'].find { |s| s['run'] == command }
  check(build && job['steps'].index(installer) < job['steps'].index(build), "#{id} must use the verified packaging command")
  expected_secrets, expected_vars = if id == 'desktop'
    [%w[MYGO_UPDATER_PRIVATE_KEY MACOS_CERTIFICATE MACOS_CERTIFICATE_PASSWORD APPLE_ID APPLE_APP_PASSWORD],
     %w[MYGO_UPDATER_PUBLIC_KEY MACOS_SIGNING_IDENTITY APPLE_TEAM_ID]]
  else
    [%w[ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD], %w[ANDROID_KEY_ALIAS ANDROID_CERT_SHA256]]
  end
  check(secret_refs.select { |job_id, _| job_id == id }.map(&:last).sort == expected_secrets.sort,
        "#{id} may receive only its signing secrets")
  env = {'VERSION' => '${{ needs.decide.outputs.version }}', 'VERSION_CODE' => '${{ needs.decide.outputs.version_code }}'}
  expected_secrets.each { |key| env[key] = '${{ secrets.' + key + ' }}' }
  expected_vars.each { |key| env[key] = '${{ vars.' + key + ' }}' }
  check(build['env'] == env, "#{id} signing inputs must be scoped to the packaging step")
  upload = action(job, 'actions/upload-artifact')
  hash = job['steps'].find { |s| s['run'] == "python3 -B tools/release/handoff.py hash #{id} \"$RUNNER_TEMP/#{id}-out\"" }
  check(hash && job['steps'].index(build) < job['steps'].index(hash) && job['steps'].index(hash) < job['steps'].index(upload),
        "#{id} must hash the verified files before uploading")
  check(upload['with'].slice('name', 'path', 'overwrite', 'if-no-files-found') == {
    'name' => "tau-#{id}", 'path' => "${{ runner.temp }}/#{id}-out/", 'if-no-files-found' => 'error'
  }, "#{id} may upload only its immutable verified directory")
  check(job['outputs'] == {'sha256' => '${{ steps.hash.outputs.sha256 }}', 'artifact_id' => '${{ steps.upload.outputs.artifact-id }}'},
        "#{id} must export independent file digests and immutable upload ID")
end
check(secret_refs.all? { |id, _| %w[desktop android].include?(id) }, 'signing secrets outside signing jobs')

smoke = jobs.fetch('linux_smoke')
check(smoke['needs'] == %w[decide desktop] && condition(smoke) == "(#{release})&&needs.desktop.outputs.artifact_id!=''" &&
      !smoke.key?('environment') && smoke['permissions'] == {'contents' => 'read'}, 'Linux smoke must be unprivileged and use finished desktop packages')
check(smoke.dig('strategy', 'matrix', 'include') == [
  {'runner' => 'ubuntu-24.04', 'arch' => 'amd64'}, {'runner' => 'ubuntu-24.04-arm', 'arch' => 'arm64'}
] && smoke['runs-on'] == '${{ matrix.runner }}', 'both native Ubuntu 24.04 runners are mandatory')
linux_download = action(smoke, 'actions/download-artifact')
check(linux_download['with'] == {
  'artifact-ids' => '${{ needs.desktop.outputs.artifact_id }}', 'path' => '${{ runner.temp }}/desktop-download'
}, 'smoke must use the original desktop artifact ID from this run')
check(smoke['steps'].any? { |s| s['run'].to_s.include?('handoff.py check-desktop') && s['run'].include?('smoke-linux.sh') &&
      s.dig('env', 'DESKTOP_SHA256') == '${{ needs.desktop.outputs.sha256 }}' }, 'smoke must check original desktop digests and launch the packaged archive')

publish = jobs.fetch('publish')
check(publish['needs'] == %w[decide desktop android linux_smoke] && publish['environment'] == 'tau-publish' &&
      publish['permissions'] == {'contents' => 'write'} && publish['runs-on'] == 'ubuntu-24.04', 'only protected publisher can write, after all builds and both smokes')
check(condition(publish) == "(#{release})&&vars.TAU_RELEASES=='true'&&needs.desktop.outputs.artifact_id!=''&&needs.android.outputs.artifact_id!=''",
      'published or incomplete plans must not enter the publisher')
check(action(publish, 'actions/download-artifact')['with'] == {
  'artifact-ids' => '${{ needs.desktop.outputs.artifact_id }},${{ needs.android.outputs.artifact_id }}',
  'path' => '${{ runner.temp }}/release-assets', 'merge-multiple' => true
}, 'publisher must use exactly the original upload IDs from this run')
check(publish['steps'].any? { |s| s['run'] == 'python3 -B tools/release/handoff.py combine' &&
      s.dig('env', 'DESKTOP_SHA256') == '${{ needs.desktop.outputs.sha256 }}' &&
      s.dig('env', 'ANDROID_SHA256') == '${{ needs.android.outputs.sha256 }}' }, 'combine producer digests, not downloaded checksums')
check(publish['steps'].last['env'] == {
  'TAU_RELEASES' => '${{ vars.TAU_RELEASES }}', 'GITHUB_REF_PROTECTED' => '${{ github.ref_protected }}',
  'GIT_TERMINAL_PROMPT' => '0', 'RELEASE_IDENTITY' => '${{ needs.decide.outputs.identity }}',
  'RELEASE_ARTIFACT_SHA256' => '${{ steps.digests.outputs.sha256 }}', 'GH_TOKEN' => '${{ github.token }}'
}, 'publisher needs exactly the original identity, digest union, push controls and job token')
puts 'Release workflow wiring OK'
