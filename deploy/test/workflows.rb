# workflow の決まりを確かめる: 自動では反映しない、鍵は許可の後の job からだけ読める
require 'yaml'
dir = File.join(ARGV[0], '.github/workflows')
flows = Dir[File.join(dir, '*.yml')].to_h { |f| [File.basename(f), YAML.safe_load(File.read(f), aliases: true)] }
check = ->(ok, message) { abort "NG: #{message}" unless ok }

{ 'cd.yml' => ['production', 'PRODUCTION'], 'cd-staging.yml' => ['staging', 'STAGING'] }.each do |name, (environment, prefix)|
  flow = flows.fetch(name)
  # YAML では on が true と読まれる
  check.(flow[true].keys == ['workflow_dispatch'], "#{name} は手動だけで始まる")
  flow['jobs'].each do |id, job|
    secrets = job.to_s.scan(/secrets\.(\w+)/).flatten.uniq
    if id == 'deploy'
      check.(job['environment'] == environment, "#{name} の deploy は #{environment} の Environment を通る")
      check.(secrets.any? && secrets.all? { |s| s.start_with?("#{prefix}_SSH_") }, "#{name} の deploy は #{prefix} の鍵だけを使う")
      check.(job['concurrency'] == { 'group' => 'gotalk-vps-deploy', 'queue' => 'max', 'cancel-in-progress' => false }, "#{name} は1つずつ反映する")
    else
      check.(secrets.empty? && !job.key?('environment'), "#{name} の #{id} は鍵を読まない")
    end
  end
  check.(flow['jobs']['deploy']['needs'].to_s.include?('resolve'), "#{name} は確かめてから反映する")
end

flows.each do |name, flow|
  next if name.start_with?('cd')
  check.(!flow.to_s.match?(/_SSH_|VPS_|cd\.yml|cd-staging/), "#{name} は反映に関わらない")
end
flows.each do |name, flow|
  # 入力の値を script に直接書き込まない
  flow['jobs'].each_value do |job|
    (job['steps'] || []).each { |s| check.(!s['run'].to_s.match?(/\$\{\{\s*(inputs|github\.event\.inputs)/), "#{name} は入力を env で渡す") }
  end
end
