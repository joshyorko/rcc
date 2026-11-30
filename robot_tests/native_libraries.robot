*** Settings ***
Library    Process
Library    OperatingSystem

*** Variables ***
${CANDIDATE}    %{RCC_NATIVE_LIBRARY_CANDIDATE=}
${BASELINE}     %{RCC_NATIVE_LIBRARY_BASELINE=}
${CACHE}        %{RCC_NATIVE_LIBRARY_CACHE=}
${SCRATCH}      %{RCC_NATIVE_LIBRARY_SCRATCH=}

*** Test Cases ***
Linux Native Libraries Resolve Across Providers And Signed Artifact Relocation
    IF    not $CANDIDATE or not $BASELINE or not $CACHE or not $SCRATCH
        Skip    Requires explicit candidate, baseline, verified Conda cache and disk-backed scratch paths.
    END
    ${platform}=    Evaluate    sys.platform    modules=sys
    IF    $platform != 'linux'
        Skip    Linux native loader qualification.
    END
    ${result}=    Run Process    python3    ${EXECDIR}/scripts/qualify_native_libraries.py
    ...    --baseline    ${BASELINE}    --candidate    ${CANDIDATE}
    ...    --cache    ${CACHE}    --scratch    ${SCRATCH}    --artifact
    ...    stdout=${OUTPUTDIR}/native-libraries.stdout
    ...    stderr=${OUTPUTDIR}/native-libraries.stderr
    ...    timeout=15min    on_timeout=terminate
    Should Be Equal As Integers    ${result.rc}    0    See native-libraries.stderr for the complete fixture diagnostic.
    ${body}=    Get File    ${SCRATCH}/receipt.json
    ${receipt}=    Evaluate    json.loads($body)    modules=json
    FOR    ${provider}    IN    rattler    micromamba
        Should Be Equal As Integers    ${receipt}[baseline-${provider}][phases][cold][exit]    6
        Should Be Equal As Integers    ${receipt}[candidate-${provider}][phases][cold][taskExit]    0
        Should Be Equal As Integers    ${receipt}[candidate-${provider}][phases][warm][taskExit]    0
    END
    Should Be Equal As Integers    ${receipt}[artifact][execution][exitCode]    0
    Should Be Equal    ${receipt}[artifact][warmCacheHit]    local-materialization
