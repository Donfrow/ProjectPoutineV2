function Get-CallbackStationReplacementTransition([string] $Scope) {
    $originalTenant = 'f5bbc6f9-e004-477e-8953-0788632f00cc'
    $secondTenant = 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
    $thirdTenant = '8bf73100-da1c-4427-9864-1129c14bb619'
    $fourthTenant = '67349c79-87c7-431d-bf04-d27844c603d7'
    $fifthTenant = 'f917bb00-4b49-41b2-9547-d00e0c2d394f'
    $sixthTenant = '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd'
    $seventhTenant = 'a6506e23-9ce8-4842-aa44-740ebe9198f4'
    $eighthTenant = '65f559ed-c2f0-48bb-843a-def14bafee2f'
    $ninthTenant = '3056064b-320d-45b2-a918-5678790372e4'
    $tenthTenant = 'b35b6261-d985-46a3-986e-54db1912cbc8'
    $eleventhTenant = '02f4f2c2-e127-4db6-b809-b19752288857'
    $twelfthTenant = 'c8c8aeac-9827-4370-82ad-925944d740a8'
    $thirteenthTenant = 'f381ea77-909e-4e73-a975-32107cfbbfa0'
    $fourteenthTenant = '2ea819eb-18aa-4b44-9167-0b0a26412452'
    $fifteenthTenant = '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791'
    $sixteenthTenant = '2782439f-0041-47ea-9384-a5c9917efeb5'
    $seventeenthTenant = 'a5842a37-8976-43c3-958a-863b1cfdba86'
    $eighteenthTenant = '7b6416af-d990-4052-a2c2-e1312a18bcad'
    if ($Scope -ceq '332dec13bf') {
        return [pscustomobject]@{
            priorScope='332dec13ae'
            readyAction='third-scope-platform-ready'
            tenant=$secondTenant
            retiredTenants=@($originalTenant,$secondTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql')
            queue='8a83c5ea-8159-460d-9e16-953b8ad9182b'
            binding='da802946-869b-4b0d-a1df-77c167a1cc32'
            platformSHA='fec4e9f7f9430d28f94ee7d3408965dcdae3e2e0ec8e6ff71a836359385ca34a'
            bootstrap='callback-station-bootstrap-f0a684de4f'
            delivery='callback-station-delivery-6e6a37e10f'
            bootstrapSecretUID='7a1e792e-c6fc-4af0-8096-fbeccfa0c5e1'
            deliverySecretUID='cafeaac1-7a19-4405-8f33-1e35e6f004c0'
            bootstrapRootUID='a16b9694-b21c-4efb-ae99-8b9bc49a2dc1'
            deliveryRootUID='ea509283-fcdf-457f-bb75-aa20fbbc3653'
        }
    }
    if ($Scope -ceq '332dec13c0') {
        return [pscustomobject]@{
            priorScope='332dec13bf'
            readyAction='fourth-scope-platform-ready'
            tenant=$thirdTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql')
            queue='0e4965da-5b82-48e6-ad93-4d993b67ee6b'
            binding='8c3b3fda-e91c-4a3b-87fc-51b8ffcf89d6'
            platformSHA='2228df2876774285ca9fed7c7a79a731d86f713321c9640179057babda6f45c5'
            bootstrap='callback-station-bootstrap-d27c9f8792'
            delivery='callback-station-delivery-721e6e49ed'
            bootstrapSecretUID='d0755f39-caec-4e82-aa7b-c050c0cd5961'
            deliverySecretUID='1de3c922-8ac5-4db2-a282-5e9e7504c849'
            bootstrapRootUID='ff2740d9-d60a-4bb4-8b8a-efa5955b16fe'
            deliveryRootUID='5bd9f33c-e45a-4c40-bd4d-e8b86aa190db'
        }
    }
    if ($Scope -ceq '332dec13d1') {
        return [pscustomobject]@{
            priorScope='332dec13c0'
            readyAction='fifth-scope-platform-ready'
            tenant=$fourthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql')
            queue='c7343f42-a584-438c-a5a8-b70559875dd6'
            binding='2d766de5-a713-4457-9fe3-85eb661f8bc4'
            platformSHA='90020dbd2b09a899875bc1780cdf2177d5bf2b449b75ccf55dcbaba86774d177'
            bootstrap='callback-station-bootstrap-d73b140d4a'
            delivery='callback-station-delivery-16e727cce9'
            bootstrapSecretUID='2fa8bbf4-bbc5-42bb-88ba-4da633687c1a'
            deliverySecretUID='648af84c-83a3-4210-a957-1ec6fd37c782'
            bootstrapRootUID='c359dd94-fc4a-4ceb-b92b-5d7a8ec03730'
            deliveryRootUID='c07ad3f8-3406-4db0-bf99-e723cd82ca0a'
        }
    }
    if ($Scope -ceq '332dec13e2') {
        return [pscustomobject]@{
            priorScope='332dec13d1'
            readyAction='sixth-scope-platform-ready'
            tenant=$fifthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql')
            queue='a349baa4-ea1d-4071-a7ef-c16071fa3e6f'
            binding='99f886e1-f162-4782-b238-05d2084482af'
            platformSHA='2824adcf26cba7a8d91ed72e4db9bc39f70021dc2a58d101965a74f8566d5530'
            bootstrap='callback-station-bootstrap-9668ef2267'
            delivery='callback-station-delivery-b820dbc97d'
            bootstrapSecretUID='2a64a5b7-4259-434a-a40d-c52ab0a49d65'
            deliverySecretUID='44637b52-0a7e-4fcd-bc69-a0a0a92343ff'
            bootstrapRootUID='057ebb18-327c-46ac-9783-1472ece6ddc3'
            deliveryRootUID='3cf6070b-b2f7-48eb-a627-f938d0b34487'
        }
    }
    if ($Scope -ceq '332dec13f3') {
        return [pscustomobject]@{
            priorScope='332dec13e2'
            readyAction='seventh-scope-platform-ready'
            tenant=$sixthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql')
            queue='8622d1a1-97f7-417a-b832-cafcebae5176'
            binding='9cc711c2-29b6-43d1-a412-e1c86bc832e6'
            platformSHA='671c819b4ca98556406f9905431f17eaa64daaec50bcdbacb20f58ad168f742c'
            bootstrap='callback-station-bootstrap-7be20e4551'
            delivery='callback-station-delivery-74ba2d1951'
            bootstrapSecretUID='db1fe71c-9c24-455e-99d4-d3c3a3cb7099'
            deliverySecretUID='658dba4e-5136-4d72-b560-ffba71fd40b5'
            bootstrapRootUID='c82c5f4c-1f01-4bb3-9eaf-57f375b2ea58'
            deliveryRootUID='41cfdc88-8802-44ff-b120-ba2264ffcc1d'
        }
    }
    if ($Scope -ceq '332dec13f4') {
        return [pscustomobject]@{
            priorScope='332dec13f3'
            readyAction='eighth-scope-platform-ready'
            tenant=$seventhTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql')
            queue='87155bf2-d923-4b5a-9714-f81d69123b1a'
            binding='0e50babf-6c09-44fb-8ee0-8df68ccb1857'
            platformSHA='f71fb1eda330f67f88f5a9c23cbb680b6af323f0921d4f88fc5dc428260d8d35'
            bootstrap='callback-station-bootstrap-fbb0ddae41'
            delivery='callback-station-delivery-c78f8c4670'
            bootstrapSecretUID='87f71977-f2e0-45ff-b683-d18c2f01724c'
            deliverySecretUID='86e6ffd9-1236-44ad-95ee-00ee8c84cd95'
            bootstrapRootUID='2ea3e012-e067-4bf4-8718-8d619e8f863a'
            deliveryRootUID='63c4c40c-5eb8-4649-8e8c-3a3499e2068e'
        }
    }
    if ($Scope -ceq '332dec13f5') {
        return [pscustomobject]@{
            priorScope='332dec13f4'
            readyAction='ninth-scope-platform-ready'
            tenant=$eighthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql')
            queue='0466359e-4ff4-4f2d-8ec7-1595b00f1dd5'
            binding='1116e30c-9ae3-4d40-bbf8-e97d1cf0c15a'
            platformSHA='5a094b77ef98ee41ea0b11d9158edf326a0e8bc02ebd6733eb128afe95914675'
            bootstrap='callback-station-bootstrap-c393b2655c'
            delivery='callback-station-delivery-3fd2012090'
            bootstrapSecretUID='7301ce5e-b129-47a2-bcea-e8ca648ee916'
            deliverySecretUID='89141953-e91f-417b-9416-96eb3a39a7a9'
            bootstrapRootUID='cbea2090-bb71-486e-8c32-abffa030a5c2'
            deliveryRootUID='1a11f204-59fb-4bb1-ac55-72dc6c78f9ca'
        }
    }
    if ($Scope -ceq '332dec13f6') {
        return [pscustomobject]@{
            priorScope='332dec13f5'
            readyAction='tenth-scope-platform-ready'
            tenant=$ninthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql')
            queue='1914d44d-16ec-4b9a-8574-0b0e9f5daac8'
            binding='8e3fe81b-5b7e-4442-88cb-e7cd93c1fe64'
            platformSHA='b0dcdfad44dce24ad1a5a5d9e5e0f0883f7eb4b1746e8e7ba982575827a53196'
            bootstrap='callback-station-bootstrap-38b1de2eaf'
            delivery='callback-station-delivery-019c047e37'
            bootstrapSecretUID='a0b13619-aaad-4f80-b449-ce97dbbb90f0'
            deliverySecretUID='c14cda4e-273f-4ae3-9831-488ae24aa60b'
            bootstrapRootUID='9b92e2cd-61b3-4eb9-b0bf-e924af4eb013'
            deliveryRootUID='8abdd200-0646-4fd3-91e9-534da6637f55'
        }
    }
    if ($Scope -ceq '332dec13f7') {
        return [pscustomobject]@{
            priorScope='332dec13f6'
            readyAction='eleventh-scope-platform-ready'
            tenant=$tenthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql')
            queue='19b388f5-d8bb-412f-91df-aa7ba448011b'
            binding='0a0b53ed-425d-46fb-abd9-dcbb29397922'
            platformSHA='99318c1568c1aea7a97f60a8209762ab723407b946d8f899d4e217cf0b3577c3'
            bootstrap='callback-station-bootstrap-7d3ef0a45a'
            delivery='callback-station-delivery-bb4b378b30'
            bootstrapSecretUID='d6563d9b-3ecc-4127-b86e-82645f5f330c'
            deliverySecretUID='fc027c3a-3fc9-487a-86bb-e5d06f52d74c'
            bootstrapRootUID='7e6ff115-1c7c-4c82-bd10-e9adc53d511f'
            deliveryRootUID='6e1a5c3b-f787-4388-b027-c5edb1d320fa'
        }
    }
    if ($Scope -ceq '332dec13f8') {
        return [pscustomobject]@{
            priorScope='332dec13f7'
            readyAction='twelfth-scope-platform-ready'
            tenant=$eleventhTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql')
            queue='d7f9487d-fdad-4c5a-a992-6c345ea4104e'
            binding='0b8ff675-7146-469a-82e4-5ca0253d6b12'
            platformSHA='1b2d4cd0c3ad917800bbb3aa97a976d57946acce6d2e3d4f706396f3f256fb7c'
            bootstrap='callback-station-bootstrap-6840d593e2'
            delivery='callback-station-delivery-79b332fbed'
            bootstrapSecretUID='22dde241-61b0-460d-a995-3b314f2eeea6'
            deliverySecretUID='9bc45fa6-7ca3-465c-88a8-e766852577cd'
            bootstrapRootUID='abe0447c-53f7-4359-a37d-04536fa57392'
            deliveryRootUID='968d61ff-e693-4392-a329-576f5ee0f9bd'
        }
    }
    if ($Scope -ceq '332dec13f9') {
        return [pscustomobject]@{
            priorScope='332dec13f8'
            readyAction='thirteenth-scope-platform-ready'
            tenant=$twelfthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant,$twelfthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql','Read-CallbackStationThirteenthPredecessor.sql')
            queue='28fcc411-124f-4543-960d-7c0b75b5051f'
            binding='9d6948cc-99c5-4593-ac22-35a9ba051150'
            platformSHA='44ddda2f06542c1d2b5c892b5dc368754ece5eb230225f9b23e3bbdf27826e0f'
            bootstrap='callback-station-bootstrap-d66a1a0380'
            delivery='callback-station-delivery-b64c3184d6'
            bootstrapSecretUID='7f6212d0-ecc2-417d-b200-3266ca6a4cd4'
            deliverySecretUID='c58ff298-0cd1-4720-9228-5394e99d6f0f'
            bootstrapRootUID='ab56e460-5ed8-4b3b-bbfa-6897f4a1f7c0'
            deliveryRootUID='9a7559f6-2a51-49eb-a388-390a3359cabb'
        }
    }
    if ($Scope -ceq '332dec13fa') {
        return [pscustomobject]@{
            priorScope='332dec13f9'
            readyAction='fourteenth-scope-platform-ready'
            tenant=$thirteenthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant,$twelfthTenant,$thirteenthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql','Read-CallbackStationThirteenthPredecessor.sql','Read-CallbackStationFourteenthPredecessor.sql')
            queue='a253eec4-efce-4778-982a-7ecf277576e1'
            binding='eeabe93b-8a29-4ea4-a952-c08ed8ce56ed'
            platformSHA='d4fbde994f63d90e2ab68c84e6354741dc9ae5a6f04b23b12717df2084163cad'
            bootstrap='callback-station-bootstrap-f80cb51acd'
            delivery='callback-station-delivery-2a69a1267a'
            bootstrapSecretUID='77879953-6d31-449d-b5c4-b35cce28182d'
            deliverySecretUID='c8022015-f8d5-45fe-9e02-073b8513198b'
            bootstrapRootUID='08e0e989-6881-4c2c-88b0-cffbbaf0cf22'
            deliveryRootUID='594c621c-594b-4342-b3d4-56425bbc3534'
        }
    }
    if ($Scope -ceq '332dec13fb') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fa'
        return [pscustomobject]@{
            priorScope='332dec13fa'
            readyAction='fifteenth-scope-platform-ready'
            tenant=$fourteenthTenant
            retiredTenants=$previous.retiredTenants + $fourteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationFifteenthPredecessor.sql'
            queue='84bb1cdd-36dd-4213-a6dc-22f060616653'
            binding='87333b4f-d078-49e3-ad01-8d0c2eaef7eb'
            platformSHA='c0815b230d29b37d85cc92f4523262e0c4d837c54628f6069a79d0bca005c4e1'
            bootstrap='callback-station-bootstrap-a1ba07d601'
            delivery='callback-station-delivery-3fa2f13d1d'
            bootstrapSecretUID='0454c30d-37c1-4a9f-b33f-78f1b38dc148'
            deliverySecretUID='2dcf05e9-f3ee-4a43-8e77-66608135870b'
            bootstrapRootUID='805ce633-4b37-4074-a3dc-2dc71e6e75f3'
            deliveryRootUID='e73430bc-f928-4796-afc2-7f04870eaea7'
        }
    }
    if ($Scope -ceq '332dec13fc') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fb'
        return [pscustomobject]@{
            priorScope='332dec13fb'
            readyAction='sixteenth-scope-platform-ready'
            tenant=$fifteenthTenant
            retiredTenants=$previous.retiredTenants + $fifteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationSixteenthPredecessor.sql'
            queue='aa7c16e8-735b-48fe-a930-be7c8b1dfc49'
            binding='ffe77a52-0b57-40fd-8b82-0d42a6d8ddfc'
            platformSHA='0f12c7dbd2396b1fd8f4ce403e24e8a934ed098956ef35a9bbb38dfa23fd95b4'
            bootstrap='callback-station-bootstrap-30cb1d07aa'
            delivery='callback-station-delivery-6dda414333'
            bootstrapSecretUID='75f6f037-ff2f-4d6a-91ab-03fd055e6218'
            deliverySecretUID='3861b9cb-c98a-4ad4-9a2c-c0a385a4e41e'
            bootstrapRootUID='6f0db893-e487-40f9-a4a0-b47418cc0ba3'
            deliveryRootUID='856623b1-2f0f-407c-a757-e3d45b687b61'
        }
    }
    if ($Scope -ceq '332dec13fd') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fc'
        return [pscustomobject]@{
            priorScope='332dec13fc'
            readyAction='seventeenth-scope-platform-ready'
            tenant=$sixteenthTenant
            retiredTenants=$previous.retiredTenants + $sixteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationSeventeenthPredecessor.sql'
            queue='1b8ee946-76d8-4483-88aa-2dace7932b59'
            binding='7d9fe961-d781-4af6-a20d-c2336e44a267'
            platformSHA='1a882fa96c3c42ad59f39fef290032e4c622c2a6beb700e9fb6a1a0b92f72c5a'
            bootstrap='callback-station-bootstrap-0c8ebfcf75'
            delivery='callback-station-delivery-e4f6421250'
            bootstrapSecretUID='55f0ce1c-b3ac-498f-8246-32c7692b1ee5'
            deliverySecretUID='cd68f8c3-7df4-4336-b631-3aed09936ed8'
            bootstrapRootUID='9cf52658-6862-4207-9b0c-ed86241fabaa'
            deliveryRootUID='1b8cd9a4-b14f-4378-9a31-14972a43eb90'
        }
    }
    if ($Scope -ceq '332dec13fe') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fd'
        return [pscustomobject]@{
            priorScope='332dec13fd'
            readyAction='eighteenth-scope-platform-ready'
            tenant=$seventeenthTenant
            retiredTenants=$previous.retiredTenants + $seventeenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationEighteenthPredecessor.sql'
            queue='7fc32426-a28d-4a3a-af38-ddbc7c7725cc'
            binding='b5714c08-fdb3-45f0-9b26-153490964e92'
            platformSHA='384f48a781bc407e27722bb0f12b649eafac6ad5292f3a2f33fef7266356850d'
            bootstrap='callback-station-bootstrap-bbce831df4'
            delivery='callback-station-delivery-702bb1c732'
            bootstrapSecretUID='baaffcd5-8842-4cd2-9f38-fb13137475c0'
            deliverySecretUID='c73bd02a-cea2-4667-9d2c-b8d5f4f6c7d7'
            bootstrapRootUID='795cf7fd-77b2-4cf3-b1a9-5d5a43acaeb5'
            deliveryRootUID='4fa232e8-cdb4-46d1-9734-90fcd9fd1441'
        }
    }
    if ($Scope -ceq '332dec13ff') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fe'
        return [pscustomobject]@{
            priorScope='332dec13fe'
            readyAction='nineteenth-scope-platform-ready'
            tenant=$eighteenthTenant
            retiredTenants=$previous.retiredTenants + $eighteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationNineteenthPredecessor.sql'
            queue='4b9add8d-a88f-45c8-b39d-ad54d8ec568b'
            binding='08f0bc49-b99c-42a0-b0a6-245a9c7eaeb4'
            platformSHA='d7701b8c79c7064de050be7d3a12a175d13828e45c75a513d46c1f30d529c0a0'
            bootstrap='callback-station-bootstrap-cde20282d4'
            delivery='callback-station-delivery-393b4e8f33'
            bootstrapSecretUID='68e264f2-1482-406f-9212-4b19866ef77b'
            deliverySecretUID='1c34860f-1258-4b3c-9341-ee194fde7ca5'
            bootstrapRootUID='0c50ed2f-5882-436b-9cd4-daa65c07fb4b'
            deliveryRootUID='c35e68b4-f230-4f68-886c-fa28ae5a3e5e'
        }
    }
}

function Get-CallbackStationDiagnosticPlatformImage([string] $Scope) {
    if ($Scope -cnotin @('332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) { return }
    $identity = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json
    if ($identity.replacement -cne '332dec13e2' -or $identity.subsequentReplacement -cne '332dec13f3' -or
        $identity.protectedReplacement -cne '332dec13f4' -or ($Scope -ceq '332dec13f5' -and $identity.preparedReplacement -cne $Scope) -or
        ($Scope -ceq '332dec13f6' -and $identity.tenthReplacement -cne $Scope) -or
        ($Scope -ceq '332dec13f7' -and $identity.eleventhReplacement -cne $Scope) -or
        $identity.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
        throw 'The commissioned diagnostic Platform image is invalid.'
    }
    if ($Scope -cin @('332dec13f8','332dec13f9')) {
        if ($identity.twelfthReplacement -cne '332dec13f8' -or
            ($Scope -ceq '332dec13f9' -and $identity.thirteenthReplacement -cne $Scope) -or $identity.twelfthPlatform -ceq $identity.platform -or
            $identity.twelfthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The replacement requires the commissioned Browser answer Platform image digest.'
        }
        return $identity.twelfthPlatform
    }
    if ($Scope -cin @('332dec13fa','332dec13fb')) {
        if ($identity.fourteenthReplacement -cne '332dec13fa' -or
            ($Scope -ceq '332dec13fb' -and $identity.fifteenthReplacement -cne $Scope) -or
            $identity.fourteenthPlatform -ceq $identity.platform -or
            $identity.fourteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The fourteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.fourteenthPlatform
    }
    if ($Scope -ceq '332dec13fc') {
        if ($identity.sixteenthReplacement -cne $Scope -or
            $identity.sixteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform) -or
            $identity.sixteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The sixteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.sixteenthPlatform
    }
    if ($Scope -ceq '332dec13fd') {
        if ($identity.seventeenthReplacement -cne $Scope -or
            $identity.seventeenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,$identity.sixteenthPlatform) -or
            $identity.seventeenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The seventeenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.seventeenthPlatform
    }
    if ($Scope -ceq '332dec13fe') {
        if ($identity.eighteenthReplacement -cne $Scope -or
            $identity.eighteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,
                $identity.sixteenthPlatform,$identity.seventeenthPlatform) -or
            $identity.eighteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The eighteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.eighteenthPlatform
    }
    if ($Scope -ceq '332dec13ff') {
        if ($identity.nineteenthReplacement -cne $Scope -or
            $identity.nineteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,
                $identity.sixteenthPlatform,$identity.seventeenthPlatform,$identity.eighteenthPlatform) -or
            $identity.nineteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The nineteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.nineteenthPlatform
    }
    $identity.platform
}
