function Assert-CallbackStationClaimRecoveryPhysical($VoicePod) {
    $ninth = $VoicePod.metadata.uid -ceq 'bbef7c9f-976b-4927-9bf2-e32bb2a56a80'
    $twelfth = $VoicePod.metadata.uid -ceq 'e6806498-2b3a-4649-a64c-293671f0a9e7'
    $fourteenth = $VoicePod.metadata.uid -ceq '909ebb22-26b2-4723-9dc3-13ca2b83886d'
    $fifteenth = $VoicePod.metadata.uid -ceq 'a74384d5-c1a2-46c1-86ab-202b3bd889bd'
    $seventeenth = $VoicePod.metadata.uid -ceq '4dbbb50f-5435-4e46-8c81-cc46ac9d91bc'
    $eighteenth = $VoicePod.metadata.uid -ceq '7401fede-456c-4ed9-9154-bb2eef8fe1a1'
    $expectedPod = if ($ninth) { 'bbef7c9f-976b-4927-9bf2-e32bb2a56a80' } else { 'ced81145-4674-4c48-854e-1856505a0e56' }
    $expectedCore = if ($ninth) { 'c06289c7-9372-4a65-a201-ed7c8d22f70f' } else { '70836e1c-c459-4711-9573-ea44e10ebf4b' }
    $expectedRollout = if ($ninth) { '019c047e37' } else { 'c78f8c4670' }
    $expectedContainer = if ($ninth) {
        'containerd://8341a3467480275b2ec3ba15a8297e308f4cb99613ae7c9857996f6e769bcd02'
    } else { 'containerd://25a007865e1101a1d656c6bffa963ec2c34cd817fe9b8d474e161d63799b122f' }
    if ($twelfth) {
        $expectedPod = 'e6806498-2b3a-4649-a64c-293671f0a9e7'
        $expectedCore = '2c35d348-ff45-4e02-bf3f-c5cfc264c795'
        $expectedRollout = 'b64c3184d6'
        $expectedContainer = 'containerd://e3dd6a64593d8a8a3a613eff531bb6d8b09f028017a07a7c7c3031e1f383e1ed'
    }
    if ($fourteenth) {
        $expectedPod = '909ebb22-26b2-4723-9dc3-13ca2b83886d'
        $expectedCore = '5ca51de1-7a16-49df-80a7-5ecef67d9701'
        $expectedRollout = '3fa2f13d1d'
        $expectedContainer = 'containerd://968a9ca7c3b9015af3a24ac117c57491c486c790029163ce6fa434c865745b86'
    }
    if ($fifteenth) {
        $expectedPod = 'a74384d5-c1a2-46c1-86ab-202b3bd889bd'
        $expectedCore = '851d7c6b-801e-4396-ae3e-cb81e7048fc2'
        $expectedRollout = '6dda414333'
        $expectedContainer = 'containerd://21658cce2e9cc69547f9634980e17cb4bce1869dad396bf32715b13d2b909347'
    }
    if ($seventeenth) {
        $expectedPod = '4dbbb50f-5435-4e46-8c81-cc46ac9d91bc'
        $expectedCore = '4d2206a2-1b94-4fa7-9940-4bf5069a4b53'
        $expectedRollout = '702bb1c732'
        $expectedContainer = 'containerd://76ecc5a6b83c0ab0e96b870eee4ead24e10ad7fe05d90f506c0d0559f9c56306'
    }
    if ($eighteenth) {
        $expectedPod = '7401fede-456c-4ed9-9154-bb2eef8fe1a1'
        $expectedCore = '0fedbbad-06c9-4bba-a10a-63999ec3e6ff'
        $expectedRollout = '393b4e8f33'
        $expectedContainer = 'containerd://4295b43f3bea55caac6dc56f3e8ad4c09ae0c25b5a3147b083636988f9b0f1e7'
    }
    if ($VoicePod.metadata.uid -cne $expectedPod -or
        $VoicePod.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $expectedRollout -or
        @($VoicePod.status.containerStatuses | Where-Object {
            $_.name -ceq 'voice-switch' -and $_.restartCount -eq 0 -and
            $_.containerID -ceq $expectedContainer
        }).Count -ne 1) { throw 'The original claimed Station native workload changed.' }
    $fileGuard = @'
exact_file() {
    test -f "$1" && test ! -L "$1"
    test "$(stat -c '%u:%g:%a:%h:%s' "$1")" = "$2"
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$3"
}
file_count() {
    test -d "$1" && test ! -L "$1"
    test "$(find "$1" -mindepth 1 ! -type d | wc -l)" -eq "$2"
}
'@
    $files = @{
        'voice-switch' = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 79ea0f921d9b860e5073d0f0ea34e9016c71f83ba9864a6f6f1225e06cdbddb6
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 1afb38886bc07b3e38db8bfad365c4b90f812a43fdbcd5d6e2e7932ce2e2b209
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 f9e95139664ad8acea6dab64e36b63a344fa9271fc09f80d4832d66ff87fd0b7
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:481 bf0bd1c1f24fb9d723e2e1f4a4e297077d1b8ebe894bc9a19f196e59d2597573
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 7d5602d4d36c65ff0eae08f269248c899351444e25f07c50ac22931657b39036
file_count /station-handoff/control 0
'@
        'station-prebridge-plan-publisher' = @'
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 81ed5c1b44e1b8bab7e78c027313ea747a98486d0dbcdad57bb501667e5b3773
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 f332ad4ff0ea86221b07cb12e18c0777516cf7925f8a01c4d652eeb5a1a1027d
'@
        'station-completion-plan-publisher' = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 1f41cab8942c4835a20270e184d30cc2c6ffad95c390cb5edc1f08e9bbee6977
'@
        'station-terminal-inspect' = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:405 04d4b8112bb8a5135b124071375095ae0f8b2d805ba1cadea78de0127e1a318a
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        'station-park-proof-reporter' = @'
file_count /station-recipient-park-proof-spool 2
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 2d6ff2ab50e2afdac641dd791a310d24cfdefd10d60468b03fcf2f9bec3dacde
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        'station-physical-bridge' = @'
file_count /station-physical-bridge-spool 1
exact_file /station-physical-bridge-spool/store/.writer.lock 65541:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        'station-recipient-broker' = 'file_count /station-recipient-admission-evidence 0'
        'station-physical-connected' = 'file_count /station-physical-connected-spool 0'
        'station-physical-end' = 'file_count /station-physical-end-spool 0'
        'station-physical-terminal-pair' = 'file_count /station-physical-terminal-pair-spool 0'
    }
    if ($ninth) {
        $files['voice-switch'] = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 d1890e4825ef71ac88249e20ac6dbaadad37d5ecbf0da142075456412582866d
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 27197d0a63871ece169a8973b194c2afca526743d776355d1640b408b228ae97
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 a6abb463b8a82c0d8b7f7bc839598761bab0758af017a082c16896a059d94caf
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:482 c72adf0df928e8ae7233715b37b02ad8b03ba7f2b555e5bd6023b770610bd512
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 c8c6629e2b08df4e16fad696fb03df0eb523cf2d98e413f16e6df8eea6993cf0
file_count /station-handoff/control 0
'@
        $files['station-prebridge-plan-publisher'] = @'
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 1958b4ee9f5f1f839f8c4b367ecef3dabec950f1e005e97c4493b373802aee0c
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 8eb5015edfefc2d37c75e275d759e8cb9cbb19ee427ce0dc99d85c624a119e9d
'@
        $files['station-completion-plan-publisher'] = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 33e6561eb259e53a8ba682a830e4dd97b0cefbe03491b30c6d7bd7d71a2ff00b
file_count /station-physical-terminal-pair-audit/input 0
file_count /station-physical-pickup-audit/input 1
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = $files['station-terminal-inspect'].
            Replace('04d4b8112bb8a5135b124071375095ae0f8b2d805ba1cadea78de0127e1a318a','2a3c275885a20ec3470b02c8c51bb154bc451f68196bc5509716bf3117454d9e')
        $files['station-park-proof-reporter'] = $files['station-park-proof-reporter'].
            Replace('2d6ff2ab50e2afdac641dd791a310d24cfdefd10d60468b03fcf2f9bec3dacde','3536141ac5c1d9bda11d1c83f16dd4f2f109bb5bef85984343f0a42a36cc9c26')
        $files['station-terminal-writer'] = 'file_count /station-physical-terminal-pair-source 0'
        $files['station-witness'] = 'file_count /station-park 0'
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-admission-plan 0
file_count /station-recipient-park-proof 0
'@
    }
    if ($twelfth) {
        $files['voice-switch'] = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 baa8dfe67edda53fd8086cd8b3bf02c18d477f043913f0ed0f4d83dc3e35c3df
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 284265fb8b53e34048e79951b6f2c05e2c1aa7c34b8e9f136e5ed5a81fe67f81
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 7cffecd58275410d1aa53b7714984076e42d94d7ea23e2a99b72bbef8ff8000e
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 fb2455d9153f9e7ae1f9fba3eb83f3727da67c043d5ffe076b901713e395b17a
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:482 600a79e61adc6004764a70337ea8b93d9caa7cd027e3ea65c5b7be70b2b31db9
file_count /station-handoff/control 0
'@
        $files['station-prebridge-plan-publisher'] = @'
file_count /station-prebridge-plans 17
exact_file /station-prebridge-plans/.admission.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 8a815e66ca50192af4fa05b530697d5315ee63de18aa5e467a942af65d26c7b3
exact_file /station-prebridge-plans/admission.json 65532:65532:440:1:816 d4ce6d1253f231e86a54e98d0faf5b9fa20b950e15f46a4392e761a961dab3a4
exact_file /station-prebridge-plans/transfer.json 65532:65532:440:1:475 1db1356a9bca56bf215a94f8df24b0c132db63e1777a5a76e428e47d547dbab4
exact_file /station-prebridge-plans/eligibility.json 65532:65532:440:1:247 016bea2a5d2419f56374b3d97ce15e5c91502bda2a9ac904967d26d741bb1b9e
exact_file /station-prebridge-plans/checkpoint.json 65532:65532:440:1:358 fb9c52f0bcfe37646dfb7f7cf0a91091b7a0738da867d7a866557feb527b778e
exact_file /station-prebridge-plans/park-challenge 65532:65532:400:1:36 9d8dbf126d9e0e908759a58ae73a6186192c09ee65da1fe35c04e81be198d519
exact_file /station-prebridge-plans/park-proof/scope.json 65532:65532:440:1:571 94ed624e0cf2b61b8f6ad61b138cb37346009f068d53fb01c007f4a649cf2105
exact_file /station-prebridge-plans/receipt-pins/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-prebridge-plans/receipt-pins/pins.json 65532:65532:440:1:220 06dc3a320eda3083570ba4bd99f0f408e401f390f28e176296e93716c1d788ea
exact_file /station-prebridge-plans/transfer-secret/ready.json 65532:65532:440:1:141 b1c86759d28844af4543e414d45078d2754d5d9d13145a25e0154db1d69e524b
exact_file /station-prebridge-plans/transfer-secret/scope.json 65532:65532:440:1:475 1db1356a9bca56bf215a94f8df24b0c132db63e1777a5a76e428e47d547dbab4
exact_file /station-prebridge-plans/terminal/custody-p8.json 65532:65532:440:1:836 605bc1bd9b60e13e8c5c4f1c1859dff8d7dd802e18cf59d4165ecb5554246774
exact_file /station-prebridge-plans/terminal/.custody-p8.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/terminal/physical.json 65532:65532:440:1:107 f8ac0600249099e003533476a16d341613d786fe054bfe2804d770dbce071070
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 db146b8791896d07f0313d6467f2c2990877622fab4798715ee959121fabed2d
exact_file /station-prebridge-plans/park-witness/scope.json 65532:65532:440:1:337 0da4d4cff74fa9017f74d47538909423a794134e01c93e7a7d20e6a221b48ca0
'@
        $files['station-completion-plan-publisher'] = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 a3d2c543c04b724acccf79caf82d08d92c6b1bbf0226168499a35ebbd2081c3d
file_count /station-physical-terminal-pair-audit/input 0
file_count /station-physical-pickup-audit/input 1
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:1325 626cb30d3448f99e815f09cbdc971859421b64cd9320ee40a01104285e2a577a
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-park-proof-reporter'] = @'
file_count /station-recipient-park-proof-spool 2
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 3a101c0154b66cdb1ac8b18a2a41c10beeda1cf16bc31929b7518b1bdb5ced38
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-writer'] = @'
file_count /station-physical-terminal-pair-source 0
'@
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-admission-plan 0
file_count /station-recipient-park-proof 0
'@
    }
    if ($fourteenth) {
        $files['voice-switch'] = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 04cdb32f78219ba312b99c0adc7bd0c735a72b4da2dd055121a5a85d157fce5d
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 463aa99a564031734844066cffdc77a8bfed732dc183d965865a01a069504dd5
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 b9099a7004b8574a0b898ba2e990008d8e2819b9f9ac5735b0fddb88131c483b
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 b3b56456930fba682ade3dd2f8144d7dc3880cb7d985807719d7642019eb6656
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:482 362383446595b8ebead50755d705d032131512c180947899017bcb3d82f7a18e
file_count /station-handoff/control 0
test "$(printf '%s' "$(/opt/freeswitch/bin/voicewatch station-recipient-admission-public-key)" | sha256sum | cut -d ' ' -f 1)" = 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
'@
        $files['station-prebridge-plan-publisher'] = @'
file_count /station-prebridge-plans 17
exact_file /station-prebridge-plans/.admission.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 51f8bb1ca5dca072e2005c9e83d6a27eaa9c1044b1cf847b8909c6183bd8bbf6
exact_file /station-prebridge-plans/admission.json 65532:65532:440:1:816 b01e293ecf39c29781d1b24369b9a59156f626353dcded498b97eb0fbb0e2afd
exact_file /station-prebridge-plans/transfer.json 65532:65532:440:1:475 be97bb12448b03e61c161e80870accea47346209a3de86bc757be0f8274c3803
exact_file /station-prebridge-plans/eligibility.json 65532:65532:440:1:247 7ed7b37ba9f3bbf98836bca9a3416eb17166d84b7741c9177b1eaaf1dfd2d4d1
exact_file /station-prebridge-plans/checkpoint.json 65532:65532:440:1:358 ba1b96a7af7cf116abf2ef8206251d56dde6bd34d780150566a3812ba3c375d8
exact_file /station-prebridge-plans/park-challenge 65532:65532:400:1:36 bfe1ef2ac3163c6d8b0231db092c08640f964865a15d38e1e45350a08ffbb665
exact_file /station-prebridge-plans/park-proof/scope.json 65532:65532:440:1:571 bfa3217d18db79c81655be90030b7844db10d3c54a17d3a9dd752aea770ca90f
exact_file /station-prebridge-plans/receipt-pins/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-prebridge-plans/receipt-pins/pins.json 65532:65532:440:1:220 a5298e83d4ec66757015b09dd2b06852b5757f75a0fbfdc1f4ba8b36f363f609
exact_file /station-prebridge-plans/transfer-secret/ready.json 65532:65532:440:1:141 e1913ba7997f28c8334c9805df55c7de4c7de48ca20754ca350e37d2687353fa
exact_file /station-prebridge-plans/transfer-secret/scope.json 65532:65532:440:1:475 be97bb12448b03e61c161e80870accea47346209a3de86bc757be0f8274c3803
exact_file /station-prebridge-plans/terminal/custody-p8.json 65532:65532:440:1:837 22aeca284f1752c10a6606e66cb0366421d7d0b8ca676d3ebd7f4f1fe9e81020
exact_file /station-prebridge-plans/terminal/.custody-p8.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/terminal/physical.json 65532:65532:440:1:107 8020fc3a043e0a4e014109d6e0116d14a813b2050256023987c2a8a038074a8d
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 6d429ed8ca73b6f6dc7e4df32ac690388fba714846a7039d7fb410513f2cbff0
exact_file /station-prebridge-plans/park-witness/scope.json 65532:65532:440:1:337 25231ab19c92665d35389aad352546b196021c9d1b40d564242e4dcddd9cc7b1
'@
        $files['station-completion-plan-publisher'] = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 bd3f78ddcaae66c57bb0e680342dfb70a4d5e52af632227d0f9164c9f7664983
file_count /station-physical-terminal-pair-audit/input 0
file_count /station-physical-pickup-audit/input 1
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:1406 0d1e4b948ac1151972717b43b5c04d81cbcd429cc601292d98cda922437c6566
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-park-proof-reporter'] = @'
file_count /station-recipient-park-proof-spool 2
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 3596b3d5375e3edc730b7ddfe540671649460b640ddb2b4fa02a921bb5085f13
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-recipient-broker'] = @'
file_count /station-recipient-admission-plan 2
file_count /station-recipient-admission-evidence 2
exact_file /station-recipient-admission-plan/input/scope.json 65532:65532:440:1:621 d318a8624b63ddc1b614faaa6b01f8424b92a4ab7db66eefff2e53ee5a4036ef
exact_file /station-recipient-admission-plan/input/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-recipient-admission-evidence/store/.spent 65539:65532:600:1:64 9f98f11faab207a3f2a1e980312912a1e6ae379028ccb0832cd988ef249ba74e
exact_file /station-recipient-admission-evidence/store/receipt.json 65539:65532:440:1:373 2f6cc99cbc417699899734994b1abb6494ccebf42451372a52331eec361b38fa
'@
        $files['station-terminal-writer'] = @'
file_count /station-physical-terminal-pair-source 0
'@
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-park-proof 0
file_count /station-physical-bridge-grant-audit 0
file_count /station-physical-pickup-native-handoff 0
'@
    }
    if ($fifteenth) {
        $files['voice-switch'] = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 9fa5aa08eddfaa4e18d9d21c279397323d6e37211336d16bd0032d8d2eead640
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 5afb8b9a71cf5e233e70c1de19b88bd238026331e150f18eb47a5d20083445d8
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 a33af56b4a92716118c471d35e7c2aea7c92f179418be9c93bf0042941a4b1ca
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 165aabab1dd79fa25ebb8fa4be6fd8d41dd99c00587bbff52eacea5fb98ac495
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:482 2fe03208196e11b193f58b4da286603a07afbc4d564a9d4f256f6f3a1561438e
file_count /station-handoff/control 0
test "$(printf '%s' "$(/opt/freeswitch/bin/voicewatch station-recipient-admission-public-key)" | sha256sum | cut -d ' ' -f 1)" = 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
'@
        $files['station-prebridge-plan-publisher'] = @'
file_count /station-prebridge-plans 17
exact_file /station-prebridge-plans/.admission.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 f9bcbc973f487d3a886fe910feb7ecfc89c47dc73abc84e91eecc3bf06e93fbe
exact_file /station-prebridge-plans/admission.json 65532:65532:440:1:816 2ffa30d06ba3f560b0bec634d9db349a85be6003ae8ef57913e60094773cc883
exact_file /station-prebridge-plans/transfer.json 65532:65532:440:1:475 e1f3324db9ea384adff2fbef948826ad24aa5c22e95392c4da5a7c0320c9b850
exact_file /station-prebridge-plans/eligibility.json 65532:65532:440:1:247 915669a59df35c21308b38da268621198af02f47c86c7c1d14f2072cda9887f0
exact_file /station-prebridge-plans/checkpoint.json 65532:65532:440:1:358 d7e88a9d3351fc3c6db2a866f725d2edba8f7b7b9f4acc379d0d34df751e2004
exact_file /station-prebridge-plans/park-challenge 65532:65532:400:1:36 0ea8c0ea859b7ab0a80424d8d58b5b5dcdcd3e3cc8badd93b0e3f26cdc457a40
exact_file /station-prebridge-plans/park-proof/scope.json 65532:65532:440:1:571 b842decc9728b9b1cc15100460aabcead87a8ebe5ce0b803e7c50bd9a80b9f15
exact_file /station-prebridge-plans/receipt-pins/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-prebridge-plans/receipt-pins/pins.json 65532:65532:440:1:220 2be89e96f0b498f4d6ed16f5a8a354542342361f982b28535ddd34a0ab247b0e
exact_file /station-prebridge-plans/transfer-secret/ready.json 65532:65532:440:1:141 27912d12e22ffe4a314c4359b0166db07f3a575178a88f423e2a19bb27a02168
exact_file /station-prebridge-plans/transfer-secret/scope.json 65532:65532:440:1:475 e1f3324db9ea384adff2fbef948826ad24aa5c22e95392c4da5a7c0320c9b850
exact_file /station-prebridge-plans/terminal/custody-p8.json 65532:65532:440:1:837 2266bc51524b2995a19f6f140e9da9c806da58424e0f6c2cd32fbda2fd54db77
exact_file /station-prebridge-plans/terminal/.custody-p8.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/terminal/physical.json 65532:65532:440:1:107 bb5f39aba0d56d94fd68aff0c730d400f53f438ca3e698433fec342a908e46fb
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 99b52b4f447efece4264dadab8d87d68c430b18861c18bddbeb314ae7b0cfe5c
exact_file /station-prebridge-plans/park-witness/scope.json 65532:65532:440:1:337 16027ba4c85c393a7fbcc843317913664ff52c01e6c779848cca8a15a78e98b2
'@
        $files['station-completion-plan-publisher'] = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 b5e442b6810f902457a94631b1f08fbef378691e4370e373748e190bcd8d36bd
file_count /station-physical-terminal-pair-audit/input 0
file_count /station-physical-pickup-audit/input 2
exact_file /station-physical-pickup-audit/input/bridge.json 65532:65532:440:1:591 ade6f38ccd524e88933f05274ee2ff2aa1b6d713e830393c5d7ad2520f29d6c5
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:3212 5d7936d2b1be5ee52e99f95c03f0ece2b42855e5b74e5f390f31bed71a2198be
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-park-proof-reporter'] = @'
file_count /station-recipient-park-proof-spool 3
exact_file /station-recipient-park-proof-spool/store/envelope.json 65540:65532:440:1:1970 0a6a5bc469c048edc2764d7e31905f44a35fa190984a671fa2ff5213a556a207
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 4781d66bac937d34c8d9bec17db1ba9ccfaca5464822331f9f8a453a8b08a955
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-physical-bridge'] = @'
file_count /station-physical-bridge-spool 3
exact_file /station-physical-bridge-spool/store/.native-spent 65541:65532:400:1:64 5bce694c5eee43a6291ffb969db900bc3f3f14b9c74b1f84ef6a898c8b3bc9c9
exact_file /station-physical-bridge-spool/store/.writer.lock 65541:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-physical-bridge-spool/store/.started.json 65541:65532:400:1:526 6fef68809399a169abdc3d91132c2dfa48974d3e886c0257fee024905b6d8446
'@
        $files['station-recipient-broker'] = @'
file_count /station-recipient-admission-plan 2
file_count /station-recipient-admission-evidence 2
exact_file /station-recipient-admission-plan/input/scope.json 65532:65532:440:1:622 03f34ed14ec79085aca3735aeb48284d4849ba7f79749fc197c9f513e79de8f2
exact_file /station-recipient-admission-plan/input/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-recipient-admission-evidence/store/.spent 65539:65532:600:1:64 41eb52b94786575c851a29f9d90f38baa8c89c7f3b9e363a5e62c1b5f7835190
exact_file /station-recipient-admission-evidence/store/receipt.json 65539:65532:440:1:373 99d94f0360972bd42e1089b45f4fa8c40a0caa32d06f01ee1fcc50fb78f59660
'@
        $files['station-terminal-writer'] = @'
file_count /station-physical-terminal-pair-source 0
'@
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-park-proof 0
file_count /station-physical-pickup-native-handoff 0
file_count /station-physical-bridge-grant-audit 1
exact_file /station-physical-bridge-grant-audit/input/grant.json 65541:65532:440:1:893 35bf4bee306468265e4763def59bb4b3572943335cbb26b3b723fe612efbe061
'@
    }
    if ($seventeenth) {
        $files['voice-switch'] = @'
exact_file /station-executor/provision.json 65532:65532:400:1:723 32e1cf89a561568bd74caa1aff203571c15aeb9091f54a96f83b6b964a035977
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 33d41f42a955ed17faa7f76841c56d2ce891098fcd65549c9c8caf5c8b483bff
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 985debb0be7f5352d9e9d13acc69c4f31e6a61a761e3d887caf5106f343cb1fb
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 69f7d7eb4e3cccf888223ce0ac9d4f6cef47f83f14843909e46a976a17763e9c
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:482 73d8a1d5bd6491569eafb763d4cbc8026cc6e4293a328c6d95ae29b7e5522096
file_count /station-handoff/control 0
test "$(printf '%s' "$(/opt/freeswitch/bin/voicewatch station-recipient-admission-public-key)" | sha256sum | cut -d ' ' -f 1)" = 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
'@
        $files['station-prebridge-plan-publisher'] = @'
file_count /station-prebridge-plans 17
exact_file /station-prebridge-plans/.admission.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 6751b6ea94f444b430f964f770ed47a17f74971311336b40615777a4c2d3872b
exact_file /station-prebridge-plans/admission.json 65532:65532:440:1:816 87edf1be6f747de7f1410aa4df841529e2e410ffcbcdbfd98d705021bc19d66c
exact_file /station-prebridge-plans/transfer.json 65532:65532:440:1:475 58dcb2f32caa95447ca3b7115efe94da885cab70252c05744e4233d64d88b3b8
exact_file /station-prebridge-plans/eligibility.json 65532:65532:440:1:247 c9f6e9b784e036bf7730cebf613d10b84560b1f1b2f2baa6f3e49a49ffe30aad
exact_file /station-prebridge-plans/checkpoint.json 65532:65532:440:1:358 090e62e58deaf8d2e0d546b56323dcd9bc291beb0e69afffc7618df4d53c63c7
exact_file /station-prebridge-plans/park-challenge 65532:65532:400:1:36 07cc2ca96b30f8f54f1daad52be0e780e40090859d65217668ca684313550e4d
exact_file /station-prebridge-plans/park-proof/scope.json 65532:65532:440:1:571 ce31bf8b7d82da29b07043643caa8bfd68b66ccd0cf9844d692d969854c0f67c
exact_file /station-prebridge-plans/receipt-pins/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-prebridge-plans/receipt-pins/pins.json 65532:65532:440:1:220 be91cc89b574daa3f02530d5065a36207f1ab47aa959295a7c1ed33faa4f5091
exact_file /station-prebridge-plans/transfer-secret/ready.json 65532:65532:440:1:141 8a3a6e9028ccf7c89b74339d8d17e6bc01b72461604efa3890e2cf90d3ccac8f
exact_file /station-prebridge-plans/transfer-secret/scope.json 65532:65532:440:1:475 58dcb2f32caa95447ca3b7115efe94da885cab70252c05744e4233d64d88b3b8
exact_file /station-prebridge-plans/terminal/custody-p8.json 65532:65532:440:1:837 c9f546a3751eaeab90a637b0629674464dd5c8a8465c131823efa2183ad7293c
exact_file /station-prebridge-plans/terminal/.custody-p8.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/terminal/physical.json 65532:65532:440:1:107 b019032cbcf1ee30ca5aa76ed98699600e24beabe3a661740f1b7335464f5c3a
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 f690bad330674896ac2df7ad22c4707c9847453408d2afa51e89db865b349ce8
exact_file /station-prebridge-plans/park-witness/scope.json 65532:65532:440:1:337 a5b843507013cb1d45189296448f80054ec73c6f3afe2fee1634944e38a24388
'@
        $files['station-completion-plan-publisher'] = @'
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 6e27d70b3ff3fd4a78557fb5a7456426c78458e73830370e1ce532367de276a3
file_count /station-physical-terminal-pair-audit/input 0
file_count /station-physical-pickup-audit/input 2
exact_file /station-physical-pickup-audit/input/bridge.json 65532:65532:440:1:591 e6307b7ef1e4b18cfda5700803f86d8e56c0c58bd500780a19b6f19edf830663
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:3211 f15fc902d9628e4554f54ec0b4d190c2104cb1e1dd46ead12b4f537a271a6a5c
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-park-proof-reporter'] = @'
file_count /station-recipient-park-proof-spool 3
exact_file /station-recipient-park-proof-spool/store/envelope.json 65540:65532:440:1:1969 0ba99a70c00c22d22b6144f83b3227ad504aeb19fbffbe8dcff46aeb83104230
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 4bc3c1d359d4b24b0ac48e46a0aed2c7cd0920ab15fc855663ea5a3cb0a5a1be
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-physical-bridge'] = @'
file_count /station-physical-bridge-spool 3
exact_file /station-physical-bridge-spool/store/.native-spent 65541:65532:400:1:64 d50c27ae1d6d36d7b2ab1a6b09c7ec0a04e7708ab2236534d57242cd46f8dbdc
exact_file /station-physical-bridge-spool/store/.writer.lock 65541:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-physical-bridge-spool/store/.started.json 65541:65532:400:1:526 f5b7e879fa4e2fd1153de3626a6102e061b34375f78c07060041ca21478d12ef
'@
        $files['station-recipient-broker'] = @'
file_count /station-recipient-admission-plan 2
file_count /station-recipient-admission-evidence 2
exact_file /station-recipient-admission-plan/input/scope.json 65532:65532:440:1:622 14f979f00433f7c8967b2d777e3e3e7b8702e77ce8550180423913fee6c33ffc
exact_file /station-recipient-admission-plan/input/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-recipient-admission-evidence/store/.spent 65539:65532:600:1:64 88803755b0c243c4b31df761d3f5954d5dc3236822fdf5a4c1ed207aeec6caf8
exact_file /station-recipient-admission-evidence/store/receipt.json 65539:65532:440:1:373 f0459e0727201d767e5e3537c82841ddfaa061ffafba1cd3533280fa049a3b76
'@
        $files['station-terminal-writer'] = @'
file_count /station-physical-terminal-pair-source 0
'@
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-park-proof 0
file_count /station-physical-pickup-native-handoff 0
file_count /station-physical-bridge-grant-audit 1
exact_file /station-physical-bridge-grant-audit/input/grant.json 65541:65532:440:1:893 a66f97e70130cf56562d43e4ab476243eeafa6b8b62b88fa9340861460e515c6
'@
    }
    if ($eighteenth) {
        $files['voice-switch'] = @'
file_count /station-handoff/control 0
exact_file /station-executor/provision.json 65532:65532:400:1:723 dda3b1c6490abccf01736e6c891110ded6c1635c534603b20fa713726b05cd03
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 2942bd126ca3cbfcbdc2af1be0aaae60e38ab0be0738607409974de2f6b8dfd6
exact_file /station-witness-provision/scope.json 65532:65532:440:1:307 5ccdb65bdf85ec87a5c3db0131ee01a36ce5ccc2595b3daa0f648acd28c229b7
exact_file /station-relay-control/input/scope.json 65532:65532:400:1:481 8ea3b3e5a4e17b710d1758db6d52b533706f6a8564243475d3f58b42b73f596e
exact_file /station-executor/ready.consumed 65532:65532:600:1:102 bc2dcb36440df5ad1adebe9a7efa778511f53b91c644499cca8af3bdda5a3133
'@
        $files['station-prebridge-plan-publisher'] = @'
file_count /station-prebridge-plans 17
exact_file /station-prebridge-plans/.admission.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/.recipient-published 65532:65532:400:1:64 1219ed94e6433f25b07146df3275a0b1952dda9d4965386c874b60c62f166b3b
exact_file /station-prebridge-plans/admission.json 65532:65532:440:1:815 1be778ab253927609ee466d6da9e48c18cc889091c3f99183cd3cab6502b4a8f
exact_file /station-prebridge-plans/transfer.json 65532:65532:440:1:475 0aa43b39f555eafe09087236aeb4f30e7e9764a2c192875ed866e484999ea67e
exact_file /station-prebridge-plans/eligibility.json 65532:65532:440:1:247 4a011c3febf266ed95e9dd1b768bd0a71eeec9af1c218fcda3d252fcbc78bca4
exact_file /station-prebridge-plans/checkpoint.json 65532:65532:440:1:358 c8249b1920600464e8e745b74630a08cbe0fb4beed434abdd1189cf43060fe49
exact_file /station-prebridge-plans/park-challenge 65532:65532:400:1:36 c7159c4926b73d66a0c80cb4e9af456d3618e70f8e4b16d210868a7d08017afe
exact_file /station-prebridge-plans/park-proof/scope.json 65532:65532:440:1:571 c78c892970346e02e0462d6eb5dab3be68327e37bb89111a0f84c67b53d5288a
exact_file /station-prebridge-plans/receipt-pins/public-key 65532:65532:440:1:64 472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5
exact_file /station-prebridge-plans/receipt-pins/pins.json 65532:65532:440:1:220 f4d9a20d2a8fff859fcc2bb2863ce358da9c4b2cd30e7d4f1a8bf866df6f2795
exact_file /station-prebridge-plans/transfer-secret/ready.json 65532:65532:440:1:141 7e58cfff790a980f2735c5aa7e20647304fa7b3352550b72e4dbcf732617f82d
exact_file /station-prebridge-plans/transfer-secret/scope.json 65532:65532:440:1:475 0aa43b39f555eafe09087236aeb4f30e7e9764a2c192875ed866e484999ea67e
exact_file /station-prebridge-plans/terminal/custody-p8.json 65532:65532:440:1:837 f4d81fe1fbba7c1aff3549557f6317eeae93e8681e7605fbb058bf94e8093a75
exact_file /station-prebridge-plans/terminal/.custody-p8.json.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
exact_file /station-prebridge-plans/terminal/physical.json 65532:65532:440:1:107 e1b9df91d93c6e70087b55072a6a63683147926378e17c74291a6283de14080e
exact_file /station-prebridge-plans/terminal/scope.json 65532:65532:440:1:382 1e2a28f4e8eeddb2461998539ba246e0db33df5830f1c80a713409e360b4cba5
exact_file /station-prebridge-plans/park-witness/scope.json 65532:65532:440:1:337 80eebca7ddd61d3fd94deca043cd848778bca3d51ef907ef5520d5729966f8bd
'@
        $files['station-completion-plan-publisher'] = @'
file_count /station-physical-end-plan/input 1
file_count /station-physical-pickup-audit/input 1
file_count /station-physical-terminal-pair-audit/input 0
exact_file /station-physical-end-plan/input/dispatch.json 65532:65532:440:1:127 a19663c6d1682360a8952c040de9f5242812b88d488147140ec0f1498d9886c0
exact_file /station-physical-pickup-audit/input/.pickup-inputs.lock 65532:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-terminal-inspect'] = @'
file_count /station-terminal-custody 2
exact_file /station-terminal-custody/terminal-custody.json 65533:65533:600:1:1326 2ecc71e9a82e8f37626544ac63542b6986b94d941b94c73e0d134ffbb0783412
exact_file /station-terminal-custody/.writer.lock 65533:65533:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-park-proof-reporter'] = @'
file_count /station-recipient-park-proof-spool 2
exact_file /station-recipient-park-proof-spool/store/.started 65540:65532:400:1:36 9c6e538cc584bc6e349ce1f60a8c516ef1e75f8d8ae65de94d6e4eb9f73acc49
exact_file /station-recipient-park-proof-spool/store/.reporter.lock 65540:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-physical-bridge'] = @'
file_count /station-physical-bridge-spool 1
exact_file /station-physical-bridge-spool/store/.writer.lock 65541:65532:600:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
        $files['station-relay'] = @'
file_count /station-terminal-report 0
file_count /station-custody-transfer-ready 0
file_count /station-physical-admission-handoff 0
file_count /station-recipient-admission-plan 0
file_count /station-recipient-park-proof 0
file_count /station-physical-bridge-grant-audit 0
file_count /station-physical-pickup-native-handoff 0
'@
        $files['station-terminal-writer'] = 'file_count /station-physical-terminal-pair-source 0'
    }
    $processGuard = @'
set -eu
for entry in /proc/[0-9]*/comm; do
    name=$(cat "$entry" 2>/dev/null) || continue
    case "$name" in voicewatch|browsermedia|timeout) exit 1 ;; esac
done
'@
    foreach ($actor in $VoicePod.spec.containers.name) {
        if ($actor -cin @('voice-observer','voice-browser')) { continue }
        $guard = $processGuard + "`n" + $fileGuard + "`n" + $files[$actor] + "`n"
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($guard -replace "`r",'')))
        Invoke-ScopedKube exec $VoicePod.metadata.name -c $actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" | Out-Null
    }
    $entry = @('exec',$VoicePod.metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    $core = Invoke-ScopedKube @entry 'global_getvar core_uuid' voice-switch
    $channels = Invoke-ScopedKube @entry 'show channels count' voice-switch
    $delivery = Invoke-ScopedKube exec $VoicePod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    if ($core -cne $expectedCore -or
        @($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or
        !$delivery.observing -or $null -eq $delivery.pending -or $delivery.pending -ne 0 -or
        (Invoke-ScopedKube get pod $VoicePod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $VoicePod.metadata.uid) {
        throw 'Claimed-runtime recovery requires the original idle core and a fully delivered observer.'
    }
    if ($ninth -and (Invoke-ScopedKube @entry 'uuid_exists bc06a8de-0ef9-48e0-a1a3-7ce10dc1d6af' voice-switch) -cne 'false') {
        throw 'The exact terminal Station leg remains present.'
    }
    if ($twelfth) {
        foreach ($leg in @('50f7cb92-7818-41c9-9448-e77152fa337e','8cdaa874-90c6-4071-bd34-a600dcfd4ae5')) {
            if ((Invoke-ScopedKube @entry "uuid_exists $leg" voice-switch) -cne 'false') {
                throw 'An exact transferred runtime leg remains present.'
            }
        }
    }
    if ($fifteenth -or $seventeenth -or $eighteenth) {
        $profile = Invoke-ScopedKube @entry 'sofia status profile voice-callback-guard' voice-switch
        foreach ($pattern in @('^SIP-IP\s+127\.0\.0\.1$', '^RTP-IP\s+127\.0\.0\.1$',
            '^BIND-URL\s+sip:mod_sofia@127\.0\.0\.1:5072;maddr=127\.0\.0\.1;transport=udp$')) {
            if (@($profile | Where-Object { $_ -cmatch $pattern }).Count -ne 1) {
                throw 'The original diagnostic recipient protection is no longer loopback-only.'
            }
        }
    }
}

function Invoke-CallbackStationClaimRecoveryBinary($Binary, [string] $Hash, [string] $PodName,
        [string] $PodUID, [string] $Actor, [string] $Operation, [string] $InputJSON, [string] $Profile) {
    $native = $Operation -cin @('native','native-check','admission-check')
    $admissionCheck = $Operation -ceq 'admission-check'
    if ($admissionCheck) {
        $relayPod = switch -CaseSensitive ($Profile) {
            'fourteenth' { '909ebb22-26b2-4723-9dc3-13ca2b83886d' }
            'fifteenth' { 'a74384d5-c1a2-46c1-86ab-202b3bd889bd' }
            'seventeenth' { '4dbbb50f-5435-4e46-8c81-cc46ac9d91bc' }
        }
        if (!$relayPod -or $PodUID -cne $relayPod -or $Actor -cne 'station-relay') {
            throw 'Admission proof requires the exact original relay.'
        }
    }
    $base = if ($admissionCheck) { '/dev/shm' } elseif ($native) { '/voice-runtime' } else { '/tmp' }
    $scratch = $null
    if ((Invoke-ScopedKube get pod $PodName -o 'jsonpath={.metadata.uid}') -cne $PodUID) {
        throw 'The exact claim recovery pod changed.'
    }
    if ($admissionCheck) {
        $shmGuard = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test -d /dev/shm && test ! -L /dev/shm
awk '$5 == "/dev/shm" {
    matches++
    for (i = 7; i <= NF && $i != "-"; i++) {}
    if ($(i+1) == "tmpfs" && $6 ~ /(^|,)rw(,|$)/ && $6 !~ /(^|,)noexec(,|$)/) good++
}
END { exit !(matches == 1 && good == 1) }' /proc/self/mountinfo
df -Pk /dev/shm | awk -v need="$1" 'NR==2 && $4 ~ /^[0-9]+$/ && $4 >= need { ok=1 } END { exit !ok }'
'@
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($shmGuard -replace "`r",'')))
        $need = [int][Math]::Ceiling($Binary.Length / 1024) + 64
        Invoke-ScopedKube exec $PodName -c $Actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se -- $need" | Out-Null
    }
    try {
        $scratch = Invoke-ScopedKube exec $PodName -c $Actor '--' mktemp -d "$base/.claim332-agent.XXXXXXXX"
        if ($scratch -cnotmatch ('\A' + [regex]::Escape($base) + '/\.claim332-agent\.[a-zA-Z0-9]{8}\z')) {
            $scratch = $null
            throw 'Invalid private recovery scratch identity.'
        }
        if ($admissionCheck -and
            (Invoke-ScopedKube exec $PodName -c $Actor '--' stat '-c%u:%g:%a' $scratch) -cne '65532:65532:700') {
            throw 'The private admission-check transport is not owned by the relay.'
        }
        Push-Location -LiteralPath $Binary.DirectoryName
        try { Invoke-ScopedKube cp --no-preserve $Binary.Name "${PodName}:$scratch/probe" -c $Actor | Out-Null }
        finally { Pop-Location }
        if ((Invoke-ScopedKube get pod $PodName -o 'jsonpath={.metadata.uid}') -cne $PodUID) {
            throw 'The exact claim recovery pod changed before execution.'
        }
        $run = @'
test -f "$1" && test ! -L "$1"
test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$2"
chmod 0500 "$1"
if [ "$#" -eq 4 ]; then exec "$1" "$3" "$4"; fi
test "$#" -eq 3
exec "$1" "$3"
'@
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($run -replace "`r",'')))
        if ($Profile -and $Profile -cnotin @('ninth','twelfth','fourteenth','fifteenth','seventeenth','eighteenth','prepark07','parked08','eligible09')) { throw 'Unexpected exact claim recovery profile.' }
        $runner = "umask 077; printf %s $encoded | base64 -d >$scratch/launch; exec /bin/sh $scratch/launch $scratch/probe $Hash $Operation $Profile"
        if ($native) {
            return Invoke-ScopedKube exec $PodName -c $Actor '--' /bin/sh -ec $runner
        }
        $reply = @($InputJSON | & $kubectl @scope exec -i $PodName -c $Actor '--' /bin/sh -ec $runner 2>$null)
        if ($LASTEXITCODE -ne 0 -or $reply.Count -ne 1) { throw 'The exact claimed Station database recovery did not commit.' }
        return $reply[0]
    } finally {
        if ($scratch -and (Invoke-ScopedKube get pod $PodName -o 'jsonpath={.metadata.uid}') -ceq $PodUID) {
            Invoke-ScopedKube exec $PodName -c $Actor '--' /bin/sh -ec "rm -f -- $scratch/probe $scratch/launch; rmdir -- $scratch" | Out-Null
        }
    }
}
